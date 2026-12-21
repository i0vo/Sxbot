package config

import "testing"

func TestDatabaseConfig(t *testing.T) {
	for _, tc := range []struct {
		name, kind, port, max, want string
		fail                        bool
	}{
		{name: "legacy", want: "postgres"},
		{name: "sqlite", kind: "sqlite", port: "unused", max: "unused", want: "sqlite"},
		{name: "postgres", kind: "postgres", port: "5432", max: "10", want: "postgres"},
		{name: "unknown", kind: "mysql", fail: true},
		{name: "bad port", kind: "postgres", port: "0", fail: true},
		{name: "bad limit", kind: "postgres", max: "0", fail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for key, value := range map[string]string{
				"OWNER_ID": "123", "GROUP_ID": "-100123", "BOT_TOKEN": "test",
				"TG_API": "https://api.telegram.org", "TG_PROXY_ENABLED": "false",
				"DB_TYPE": tc.kind, "DB_FILE": "", "DB_PORT": tc.port, "DB_MAX": tc.max,
			} {
				t.Setenv(key, value)
			}
			cfg, err := Load()
			if (err != nil) != tc.fail {
				t.Fatalf("unexpected error: %v", err)
			}
			if !tc.fail && (cfg.DBType != tc.want || cfg.DBFile != "data/sxbot.db") {
				t.Fatalf("unexpected database settings: type=%q file=%q", cfg.DBType, cfg.DBFile)
			}
		})
	}
}
