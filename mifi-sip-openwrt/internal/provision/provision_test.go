package provision

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kanoqwq/e5-sip-gateway/internal/config"
)

func fixture(t *testing.T) (Store, config.Config, *time.Time) {
	t.Helper()
	now := time.Date(2026, 11, 9, 1, 0, 0, 0, time.UTC)
	c := config.Default()
	c.Enabled = true
	c.Accounts = []config.Account{{Username: "phone", Password: `private-<&"-password`, Enabled: true, SIM: 1, Incoming: true}}
	return Store{Dir: filepath.Join(t.TempDir(), "grants"), Now: func() time.Time { return now }}, c, &now
}
func token(t *testing.T, code Code) string {
	t.Helper()
	u, e := url.Parse(code.URL)
	if e != nil {
		t.Fatal(e)
	}
	return u.Query().Get("token")
}
func TestCodeXMLQRAndTransientProvisioning(t *testing.T) {
	s, c, _ := fixture(t)
	code, err := s.Create(c, "phone", "https://192.168.9.1:8443")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(code.URL, "https://192.168.9.1:8443/cgi-bin/e5-sip-provision?token=") || strings.Contains(code.URL, c.Accounts[0].Password) {
		t.Fatal("bad provisioning URL")
	}
	pngData, e := base64.StdEncoding.DecodeString(strings.TrimPrefix(code.PNG, "data:image/png;base64,"))
	if e != nil {
		t.Fatal(e)
	}
	img, e := png.Decode(bytes.NewReader(pngData))
	if e != nil || img.Bounds().Dx() != 320 {
		t.Fatal("QR image missing", e)
	}
	for i := 0; i < 2; i++ { // Mobile client HTTP retries must not burn a valid code.
		raw, e := s.Read(c, token(t, code))
		if e != nil {
			t.Fatal(e)
		}
		var doc document
		if e = xml.Unmarshal(raw, &doc); e != nil {
			t.Fatal(e)
		}
		fields := map[string]map[string]string{}
		for _, section := range doc.Sections {
			fields[section.Name] = map[string]string{}
			for _, e := range section.Entries {
				fields[section.Name][e.Name] = e.Value
			}
		}
		if fields["auth_info_0"]["passwd"] != c.Accounts[0].Password || fields["proxy_0"]["reg_identity"] != "sip:phone@192.168.9.1:5060" || fields["misc"]["transient_provisioning"] != "1" {
			t.Fatal("Linphone config mismatch")
		}
		if fields["proxy_0"]["reg_route"] != "sip:192.168.9.1:5060;transport=udp;lr" {
			t.Fatal("outbound calls/messages do not have a gateway route")
		}
		// Match liblinphone's sequential codec reader: a legacy disabled PCMU
		// later in the old list must never override the new enabled payload.
		if fields["audio_codec_1"]["mime"] != "" || fields["misc"]["add_missing_audio_codecs"] != "0" || fields["audio_codec_0"]["enabled"] != "1" {
			t.Fatal("old codec list is still inherited")
		}
	}
	info, _ := os.Stat(s.Dir)
	if info.Mode().Perm() != 0700 {
		t.Fatal("grant directory permissions")
	}
	raw, _ := os.ReadFile(s.path("phone"))
	if strings.Contains(string(raw), c.Accounts[0].Password) || strings.Contains(string(raw), token(t, code)) {
		t.Fatal("plaintext secret persisted")
	}
}
func TestCodeRotationRevocationExpiryAndAccountChanges(t *testing.T) {
	s, c, now := fixture(t)
	create := func() Code {
		t.Helper()
		code, e := s.Create(c, "phone", "http://router.lan")
		if e != nil {
			t.Fatal(e)
		}
		return code
	}
	old := create()
	current := create()
	if _, e := s.Read(c, token(t, old)); e == nil {
		t.Fatal("old code still works")
	}
	if _, e := s.Read(c, token(t, current)); e != nil {
		t.Fatal(e)
	}
	if e := s.Revoke("phone"); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Read(c, token(t, current)); e == nil {
		t.Fatal("revoked code works")
	}
	current = create()
	*now = now.Add(5 * time.Minute)
	if _, e := s.Read(c, token(t, current)); e == nil {
		t.Fatal("expired code works")
	}
	current = create()
	c.Accounts[0].SIM = 0
	if _, e := s.Read(c, token(t, current)); e == nil {
		t.Fatal("SIM change did not invalidate")
	}
	current = create()
	c.Accounts[0].Enabled = false
	if _, e := s.Read(c, token(t, current)); e == nil {
		t.Fatal("disabled account accepted")
	}
	if _, e := s.Create(c, "phone", "http://router.lan"); e == nil {
		t.Fatal("disabled account created code")
	}
}
func TestOriginAndMalformedTokensNeverExposeConfiguration(t *testing.T) {
	s, c, _ := fixture(t)
	for _, origin := range []string{"", "javascript:bad", "http://name:password@router", "http://router/path", "http://router?x=1", "http://router#x", "http://router:99999", "http://router\\evil", "http://router\n"} {
		if _, e := s.Create(c, "phone", origin); e != ErrOrigin {
			t.Fatalf("accepted origin %q: %v", origin, e)
		}
	}
	for _, bad := range []string{"", "../config.json", strings.Repeat("a", 63), strings.Repeat("0", 64)} {
		if raw, e := s.Read(c, bad); e == nil || raw != nil {
			t.Fatal("malformed grant exposed data")
		}
	}
}
func TestCGIMethodsFailuresAndCaching(t *testing.T) {
	s, c, _ := fixture(t)
	code, _ := s.Create(c, "phone", "http://router.lan")
	query := "token=" + token(t, code)
	load := func(v string) ([]byte, error) { return s.Read(c, v) }
	for _, method := range []string{"GET", "HEAD"} {
		var out bytes.Buffer
		CGI(&out, method, query, load)
		result := out.String()
		if !strings.Contains(result, "Status: 200 OK") || !strings.Contains(result, "Cache-Control: no-store, private") {
			t.Fatal(result)
		}
		if method == "HEAD" && strings.Contains(result, "<config") {
			t.Fatal("HEAD leaked body")
		}
	}
	for _, q := range []string{"token=bad", query + "&token=other", query + "&extra=1"} {
		var out bytes.Buffer
		CGI(&out, "GET", q, load)
		if !strings.HasPrefix(out.String(), "Status: 404") || strings.Contains(out.String(), c.Accounts[0].Password) {
			t.Fatal("unsafe CGI failure")
		}
	}
	var out bytes.Buffer
	CGI(&out, "POST", query, load)
	if !strings.HasPrefix(out.String(), "Status: 405") {
		t.Fatal("accepted POST")
	}
}
func TestConcurrentCodesRemainBoundedAndSymlinkDirectoryRejected(t *testing.T) {
	s, c, _ := fixture(t)
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, e := s.Create(c, "phone", "http://router.lan"); e != nil {
				t.Error(e)
			}
		}()
	}
	wg.Wait()
	entries, _ := os.ReadDir(s.Dir)
	if len(entries) != 2 {
		t.Fatal("per-account grants accumulated", len(entries))
	}
	bad := Store{Dir: filepath.Join(t.TempDir(), "symlink")}
	os.Symlink(s.Dir, bad.Dir)
	if _, e := bad.Create(c, "phone", "http://router.lan"); e == nil {
		t.Fatal("followed grant directory symlink")
	}
}

func TestYakAccountJSONAndQR(t *testing.T) {
	s, c, _ := fixture(t) // account phone, SIM 1, listen 192.168.9.1:5060, realm e5.local
	raw, err := yakAccountJSON(c, c.Accounts[0])
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Type    string         `json:"type"`
		Version int            `json:"version"`
		Account map[string]any `json:"account"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Type != "yakphone.sip-account" || doc.Version != 1 {
		t.Fatal("bad yak document header", string(raw))
	}
	want := map[string]any{
		"name": "SIM卡1", "displayName": "SIM卡1", "server": "e5.local",
		"port": float64(5060), "transport": "UDP", "username": "phone",
		"password": c.Accounts[0].Password, "expires": float64(300),
		"isEnabled": true, "randomContactUsername": false, "dtmfMode": "auto",
		"srtpMode": "none", "disableVideo": true,
		"outboundProxy": "192.168.9.1:5060", "outboundProxy2": nil,
		"mediaNATMode": "auto", "stunServer": nil, "turnServer": nil,
		"forceRelayOnWifi": false, "callerIDMode": "default",
		"callerIDHeader": "p_preferred_identity", "preferredIdentity": nil,
		"clientCertPEM": nil, "caCertPEM": nil,
	}
	for k, v := range want {
		if doc.Account[k] != v {
			t.Fatalf("yak account %s = %v, want %v", k, doc.Account[k], v)
		}
	}
	if codecs, ok := doc.Account["enabledAudioCodecs"].([]any); !ok || len(codecs) != 1 || codecs[0] != "PCMU" {
		t.Fatal("yak codecs mismatch", doc.Account["enabledAudioCodecs"])
	}
	if headers, ok := doc.Account["customSIPHeaders"].([]any); !ok || len(headers) != 0 {
		t.Fatal("yak custom headers mismatch", doc.Account["customSIPHeaders"])
	}
	// SIM 0 is the physical SIM卡2.
	other := c.Accounts[0]
	other.SIM = 0
	raw, err = yakAccountJSON(c, other)
	if err != nil || !strings.Contains(string(raw), `"name":"SIM卡2"`) {
		t.Fatal("sim0 yak name mismatch", string(raw), err)
	}
	// CreatePair carries one Yak QR per selected account.
	c.Accounts = append(c.Accounts, config.Account{Username: "phone2", Password: "second-password", Enabled: true, SIM: 0, Incoming: true})
	code, err := s.CreatePair(c, "phone", "phone2", "http://router.lan")
	if err != nil {
		t.Fatal(err)
	}
	if len(code.Yak) != 2 || code.Yak[0].Username != "phone" || code.Yak[0].SIM != 1 || code.Yak[1].Username != "phone2" || code.Yak[1].SIM != 0 {
		t.Fatal("yak codes mismatch", code.Yak)
	}
	for _, y := range code.Yak {
		pngData, e := base64.StdEncoding.DecodeString(strings.TrimPrefix(y.PNG, "data:image/png;base64,"))
		if e != nil {
			t.Fatal(e)
		}
		img, e := png.Decode(bytes.NewReader(pngData))
		if e != nil || img.Bounds().Dx() != 320 {
			t.Fatal("yak QR image missing", e)
		}
	}
}
