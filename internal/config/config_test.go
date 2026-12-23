package config

import "testing"

func TestDatabaseCache(t *testing.T) {
	for _, c := range []struct {
		name, env string
		args      []string
		want      int // 0 = refused
	}{
		{name: "default", want: 64},
		{name: "variable", env: "128", want: 128},
		{name: "flag wins", env: "128", args: []string{"--db-cache-mb", "32"}, want: 32},
		{name: "minimum", env: "16", want: 16},
		{name: "maximum", env: "1024", want: 1024},
		{name: "too small", env: "15"},
		{name: "too large", env: "1025"},
		{name: "negative", args: []string{"--db-cache-mb=-64"}},
		{name: "not a number", env: "64MB"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("WAYWATCH_DB_CACHE_MB", c.env)
			cfg, err := Load(c.args)
			if c.want == 0 {
				if err == nil {
					t.Fatalf("accepted %d", cfg.DatabaseCacheMB)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if cfg.DatabaseCacheMB != c.want {
				t.Fatalf("cache = %d MB, want %d", cfg.DatabaseCacheMB, c.want)
			}
		})
	}
}
