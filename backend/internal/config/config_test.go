package config

import "testing"

func TestAdminEmailAllowlist(t *testing.T) {
	cfg := &Config{AdminEmails: splitEmails(" Admin@Example.com, ,moderator@example.com ")}

	if !cfg.IsAdminEmail("admin@example.COM") {
		t.Fatal("expected admin email match to ignore case and whitespace")
	}
	if cfg.IsAdminEmail("user@example.com") {
		t.Fatal("unexpected admin email match")
	}
	if cfg.IsAdminEmail(" ") {
		t.Fatal("empty email must not be an admin")
	}
}
