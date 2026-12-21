package servers

import (
	"strings"
	"testing"
)

func TestValidateLocalDBPath(t *testing.T) {
	for _, ok := range []string{"", "/media-db/library.db", `C:\data\library.db`, "C:/data/library.db"} {
		if err := ValidateLocalDBPath(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"library.db", "./x.db", "/a\x00b", "/" + string(make([]byte, 0)) + func() string {
		b := make([]byte, 1100)
		for i := range b {
			b[i] = 'a'
		}
		return string(b)
	}()} {
		if err := ValidateLocalDBPath(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestValidateLocalDBValue(t *testing.T) {
	for _, ok := range []string{"", "/a/b.db", "postgres://u:p@h:5432/silo", "postgresql://h/silo?sslmode=disable"} {
		if err := ValidateLocalDBValue(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"rel.db", "postgres://", "postgres://h", "postgres://h/", "postgres://u:p@/db", "postgres://h/" + strings.Repeat("a", 2100)} {
		if err := ValidateLocalDBValue(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
