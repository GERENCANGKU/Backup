package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidationAndPrivateAtomicStore(t *testing.T) {
	c := Default()
	c.Accounts = []Account{{Username: "phone", Password: "long-random-password", Enabled: true, SIM: 1}}
	path := filepath.Join(t.TempDir(), "settings/config.json")
	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}
	if mode, _ := os.Stat(path); mode.Mode().Perm() != 0600 {
		t.Fatal("credentials not private")
	}
	got, err := Load(path)
	if err != nil || got.Accounts[0].SIM != 1 {
		t.Fatal(got, err)
	}
	redacted := got.Redacted()
	if redacted.Accounts[0].Password != "" || got.Accounts[0].Password == "" {
		t.Fatal("redaction mutated the secret store")
	}
	got.Accounts[0].SIM = 3
	if Save(path, got) == nil {
		t.Fatal("invalid SIM accepted")
	}
	kept, _ := Load(path)
	if kept.Accounts[0].SIM != 1 {
		t.Fatal("failed save damaged the store")
	}
	for _, address := range []string{"0.0.0.0:5060", "8.8.8.8:5060", "[::]:5060", "192.168.9.1:0", "192.168.9.1:5060oops"} {
		bad := c
		bad.Listen = address
		if bad.Validate() == nil {
			t.Fatal(address)
		}
	}
	c.Accounts = append(c.Accounts, c.Accounts[0])
	if c.Validate() == nil {
		t.Fatal("duplicate user accepted")
	}
}
func TestConfigDoesNotAcceptTrailingDocuments(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	if err := Save(path, Default()); err != nil {
		t.Fatal(err)
	}
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	f.WriteString("{}")
	f.Close()
	if _, err := Load(path); err == nil {
		t.Fatal("trailing object accepted")
	}
}
func TestRandomPasswords(t *testing.T) {
	a, e := NewPassword()
	b, f := NewPassword()
	if e != nil || f != nil || a == b || len(a) != 36 || strings.ContainsAny(a, "\n\r") {
		t.Fatal("password generation failed")
	}
}

func TestMigrateRemovesRetiredFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := Default()
	cfg.Accounts = []Account{{Username: "phone", Password: "long-random-password", Enabled: true, SIM: 1}}
	if err := Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	fields["retired_feature"] = map[string]any{"enabled": true}
	raw, _ = json.Marshal(fields)
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(path); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil || len(got.Accounts) != 1 || got.Accounts[0].Username != "phone" {
		t.Fatal(got, err)
	}
	raw, _ = os.ReadFile(path)
	if strings.Contains(string(raw), "retired_feature") {
		t.Fatal("retired field remained after migration")
	}
}

func TestSMSFilterPassAndValidate(t *testing.T) {
	if !(SMSFilter{}).Pass("10690000", "anything") {
		t.Fatal("zero filter must pass all")
	}
	black := SMSFilter{NumberMode: "black", NumberPatterns: "^106[0-9]+$", BodyMode: "black", BodyPatterns: "欠款\n信用卡"}
	if black.Pass("10690000", "hello") || black.Pass("13800000000", "您的信用卡账单") || !black.Pass("13800000000", "hello") {
		t.Fatal("blacklist mismatch")
	}
	white := SMSFilter{BodyMode: "white", BodyPatterns: "验证码"}
	if white.Pass("1", "hello") || !white.Pass("1", "您的验证码是1234") {
		t.Fatal("whitelist mismatch")
	}
	if !(SMSFilter{BodyMode: "white"}).Pass("1", "hello") {
		t.Fatal("empty whitelist must not withhold all")
	}
	if !(SMSFilter{BodyMode: "black", BodyPatterns: "[invalid"}).Pass("1", "hello") {
		t.Fatal("invalid pattern must never match or crash")
	}
	icase := SMSFilter{BodyMode: "black", BodyPatterns: "promo", IgnoreCase: true}
	if icase.Pass("1", "PROMO sale") {
		t.Fatal("ignore case mismatch")
	}
	for _, bad := range []SMSFilter{
		{NumberMode: "bogus"},
		{BodyMode: "black", BodyPatterns: "[invalid"},
	} {
		if bad.Validate() == nil {
			t.Fatal("invalid filter accepted", bad)
		}
	}
	many := SMSFilter{BodyMode: "black"}
	for i := 0; i < 33; i++ {
		many.BodyPatterns += "x\n"
	}
	if many.Validate() == nil {
		t.Fatal("33 patterns accepted")
	}
	long := SMSFilter{BodyMode: "black", BodyPatterns: string(make([]byte, 513))}
	if long.Validate() == nil {
		t.Fatal("513-byte pattern accepted")
	}
}
