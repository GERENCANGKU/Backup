package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
)

type Account struct {
	Username string `json:"username"`
	Password string `json:"password,omitempty"`
	Enabled  bool   `json:"enabled"`
	SIM      int    `json:"sim"`
	Incoming bool   `json:"incoming"`
}

// SMSFilter controls which incoming SMS are delivered to SIP clients.
// Modes are "off", "white" (only matches pass) and "black" (matches are
// withheld). Patterns are one regular expression per line.
type SMSFilter struct {
	NumberMode     string `json:"number_mode,omitempty"`
	NumberPatterns string `json:"number_patterns,omitempty"`
	BodyMode       string `json:"body_mode,omitempty"`
	BodyPatterns   string `json:"body_patterns,omitempty"`
	IgnoreCase     bool   `json:"ignore_case,omitempty"`
}

type Config struct {
	Version        int       `json:"version"`
	Enabled        bool      `json:"enabled"`
	Listen         string    `json:"listen"`
	AdvertiseIP    string    `json:"advertise_ip"`
	Realm          string    `json:"realm"`
	VoiceStatus    string    `json:"voice_status"`
	PreferWideband bool      `json:"prefer_wideband,omitempty"`
	MuteE5Receiver bool      `json:"mute_e5_receiver,omitempty"`
	Accounts       []Account `json:"accounts"`
	SMSFilter      SMSFilter `json:"sms_filter,omitempty"`
	// SMSDelivery gates delivering incoming SMS to SIP clients.
	// nil means enabled (the default for existing installations).
	// While disabled, SMS are withheld and delivered after re-enabling.
	SMSDelivery *bool `json:"sms_delivery,omitempty"`
}

// SMSDeliveryEnabled reports whether incoming SMS are delivered to
// SIP clients. Unset means enabled.
func (c Config) SMSDeliveryEnabled() bool {
	return c.SMSDelivery == nil || *c.SMSDelivery
}

func Default() Config {
	return Config{Version: 1, Listen: "192.168.9.1:5060", Realm: "e5.local",
		VoiceStatus: "/run/e5-voice-audio/status.json", Accounts: []Account{}}
}

var usernamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,31}$`)
var realmPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,63}$`)

func (c Config) Validate() error {
	if c.Version != 1 {
		return errors.New("unsupported_config_version")
	}
	host, port, err := net.SplitHostPort(c.Listen)
	if err != nil {
		return errors.New("invalid_listen_address")
	}
	ip := net.ParseIP(host)
	if ip == nil || ip.To4() == nil || ip.IsUnspecified() || !(ip.IsPrivate() || ip.IsLoopback()) {
		return errors.New("listen_must_be_a_lan_ipv4_address")
	}
	var n int
	if _, err := fmt.Sscanf(port, "%d", &n); err != nil || n < 1024 || n > 65535 || fmt.Sprint(n) != port {
		return errors.New("invalid_sip_port")
	}
	if c.AdvertiseIP != "" {
		a := net.ParseIP(c.AdvertiseIP)
		if a == nil || a.To4() == nil || a.IsUnspecified() || !(a.IsPrivate() || a.IsLoopback()) {
			return errors.New("invalid_advertise_address")
		}
	}
	if !realmPattern.MatchString(c.Realm) {
		return errors.New("invalid_realm")
	}
	if c.VoiceStatus != "/run/e5-voice-audio/status.json" {
		return errors.New("invalid_voice_status_path")
	}
	if err := c.SMSFilter.Validate(); err != nil {
		return err
	}
	if len(c.Accounts) > 16 {
		return errors.New("too_many_accounts")
	}
	seen := map[string]bool{}
	for _, a := range c.Accounts {
		if !usernamePattern.MatchString(a.Username) || seen[a.Username] {
			return errors.New("invalid_or_duplicate_account")
		}
		seen[a.Username] = true
		if len(a.Password) < 12 || len(a.Password) > 128 || strings.ContainsAny(a.Password, "\x00\r\n") {
			return errors.New("password_must_be_12_to_128_characters")
		}
		if a.SIM != 0 && a.SIM != 1 {
			return errors.New("invalid_sim")
		}
	}
	return nil
}

// Migrate removes top-level fields retired by newer releases so an
// upgraded installation can keep its existing accounts and settings.
func Migrate(path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if len(raw) > 128*1024 {
		return errors.New("invalid_config_document")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	known := map[string]bool{}
	typ := reflect.TypeOf(Config{})
	for i := 0; i < typ.NumField(); i++ {
		name := strings.Split(typ.Field(i).Tag.Get("json"), ",")[0]
		if name != "" && name != "-" {
			known[name] = true
		}
	}
	changed := false
	for name := range fields {
		if !known[name] {
			delete(fields, name)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	clean, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	var cfg Config
	decoder := json.NewDecoder(strings.NewReader(string(clean)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&cfg); err != nil {
		return err
	}
	return Save(path, cfg)
}

func Load(path string) (Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return Config{}, err
	}
	defer f.Close()
	d := json.NewDecoder(io.LimitReader(f, 128*1024+1))
	d.DisallowUnknownFields()
	var c Config
	if err := d.Decode(&c); err != nil {
		return c, err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return c, errors.New("invalid_config_document")
	}
	return c, c.Validate()
}

func Save(path string, c Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(directory, ".config-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := f.Chmod(0600); err != nil {
		f.Close()
		return err
	}
	err = json.NewEncoder(f).Encode(c)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	dir, err := os.Open(directory)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func NewPassword() (string, error) {
	b := make([]byte, 18)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func (c Config) Redacted() Config {
	c.Accounts = append([]Account{}, c.Accounts...)
	for i := range c.Accounts {
		c.Accounts[i].Password = ""
	}
	return c
}

// Validate rejects malformed filter settings at save time so a bad
// pattern can never break SMS delivery at runtime. Empty pattern lists
// are allowed in every mode: a white list with no patterns passes
// everything rather than withholding all SMS.
func (f SMSFilter) Validate() error {
	for _, item := range []struct{ mode, patterns string }{
		{f.NumberMode, f.NumberPatterns}, {f.BodyMode, f.BodyPatterns},
	} {
		switch item.mode {
		case "", "off", "white", "black":
		default:
			return errors.New("invalid_sms_filter_mode")
		}
		lines := FilterPatterns(item.patterns)
		if len(lines) > 32 {
			return errors.New("too_many_sms_filter_patterns")
		}
		for _, line := range lines {
			if len(line) > 512 {
				return errors.New("sms_filter_pattern_too_long")
			}
			pattern := line
			if f.IgnoreCase {
				pattern = "(?i)" + pattern
			}
			if _, err := regexp.Compile(pattern); err != nil {
				return errors.New("invalid_sms_filter_pattern")
			}
		}
	}
	return nil
}

// FilterPatterns splits a pattern block into trimmed non-empty lines.
func FilterPatterns(block string) []string {
	var out []string
	for _, line := range strings.Split(block, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

func filterMatch(value, block string, ignoreCase bool) bool {
	for _, line := range FilterPatterns(block) {
		pattern := line
		if ignoreCase {
			pattern = "(?i)" + pattern
		}
		// An uncompilable pattern (hand-edited config) never matches
		// instead of crashing or withholding everything.
		if re, err := regexp.Compile(pattern); err == nil && re.MatchString(value) {
			return true
		}
	}
	return false
}

func filterPass(mode, value, block string, ignoreCase bool) bool {
	switch mode {
	case "white":
		if len(FilterPatterns(block)) == 0 {
			return true
		}
		return filterMatch(value, block, ignoreCase)
	case "black":
		return !filterMatch(value, block, ignoreCase)
	default:
		return true
	}
}

// Pass reports whether an incoming SMS may be delivered to SIP clients.
// Number and body rules must both pass. The zero value passes all.
func (f SMSFilter) Pass(number, body string) bool {
	return filterPass(f.NumberMode, number, f.NumberPatterns, f.IgnoreCase) &&
		filterPass(f.BodyMode, body, f.BodyPatterns, f.IgnoreCase)
}
