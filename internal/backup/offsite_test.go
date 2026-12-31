package backup

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
)

// The published example of the AWS documentation, "Signature Calculations for
// the Authorization Header: GET Object".
func TestSignMatchesAWSExample(t *testing.T) {
	s, err := NewS3("https://examplebucket.s3.amazonaws.com", "", "AKIAIOSFODNN7EXAMPLE", "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY") // gitleaks:allow
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest("GET", s.Target()+"/test.txt", nil)
	req.Header.Set("Range", "bytes=0-9")
	req.Header.Set("X-Amz-Content-Sha256", emptySHA256)
	s.sign(req, time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC))
	want := "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request, SignedHeaders=host;range;x-amz-content-sha256;x-amz-date, " +
		"Signature=f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41"
	if got := req.Header.Get("Authorization"); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestNewS3RefusesBadAddresses(t *testing.T) {
	for _, u := range []string{"", "s3://bucket", "https://", "https://user:pw@host/b", "https://host/b?x=1", "https://host/my bucket", "https://host/a%2Fb"} {
		if _, err := NewS3(u, "", "k", "s"); err == nil {
			t.Errorf("%q was accepted", u)
		}
	}
	if _, err := NewS3("https://host/bucket", "", "k", ""); err == nil {
		t.Error("a missing secret key was accepted")
	}
}

func TestEncryptedBackupIsCopiedAndRestored(t *testing.T) {
	uploadRetryWait = time.Millisecond
	var mu sync.Mutex
	objects := map[string][]byte{}
	fail := 1
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if fail > 0 {
			fail--
			http.Error(w, "<Error><Code>SlowDown</Code></Error>", 503)
			return
		}
		switch r.Method {
		case "PUT":
			objects[r.URL.Path], _ = io.ReadAll(r.Body)
		case "DELETE":
			delete(objects, r.URL.Path)
		}
	}))
	defer srv.Close()

	ctx, dir := context.Background(), t.TempDir()
	db, err := database.Open(ctx, filepath.Join(dir, "waywatch.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.W.Exec(`INSERT INTO settings(key,value,updated_at) VALUES('marker','"findable-text"',0)`); err != nil {
		t.Fatal(err)
	}
	m := New(db, filepath.Join(dir, "backups"))
	m.Keep, m.Passphrase = 1, "correct horse battery"
	if m.Offsite, err = NewS3(srv.URL+"/bucket/ww/", "", "k", "s"); err != nil {
		t.Fatal(err)
	}
	wait := func(name string) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			if st := m.OffsiteStatus(); !st.Uploading && (st.LastName == name || st.Error != "") {
				return
			}
			if time.Now().After(end) {
				t.Fatalf("status = %+v", m.OffsiteStatus())
			}
		}
	}

	// The first attempt fails, the second works.
	first, err := m.Create(ctx, "auto")
	if err != nil {
		t.Fatal(err)
	}
	wait(first.Name)
	if !Encrypted(first.Name) || !ValidName(first.Name) {
		t.Errorf("name = %s", first.Name)
	}
	file := filepath.Join(dir, "backups", first.Name)
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if !bytes.Equal(objects["/bucket/ww/"+first.Name], raw) {
		t.Error("the copy differs from the backup")
	}
	mu.Unlock()
	if bytes.Contains(raw, []byte("findable-text")) || !bytes.HasPrefix(raw, []byte("age-encryption.org/v1")) {
		t.Error("the backup is not encrypted")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "backups", "*.partial")); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}

	to := filepath.Join(dir, "restored.db")
	for _, pw := range []string{"", "another passphrase"} {
		if _, err := Restore(ctx, file, to, pw); err == nil {
			t.Errorf("restored with passphrase %q", pw)
		}
	}
	if _, err := Restore(ctx, file, to, m.Passphrase); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(to + ".decrypting"); !os.IsNotExist(err) {
		t.Error("the decrypted copy was left behind")
	}
	restored, err := database.Open(ctx, to)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	var v string
	if err := restored.R.QueryRow(`SELECT value FROM settings WHERE key='marker'`).Scan(&v); err != nil || v != `"findable-text"` {
		t.Errorf("marker = %q %v", v, err)
	}

	// The second automatic backup replaces the first one there too. Names
	// have a resolution of one second.
	time.Sleep(1100 * time.Millisecond)
	second, err := m.Create(ctx, "auto")
	if err != nil {
		t.Fatal(err)
	}
	wait(second.Name)
	mu.Lock()
	if len(objects) != 1 || objects["/bucket/ww/"+second.Name] == nil {
		t.Errorf("stored: %d objects", len(objects))
	}
	fail = 3
	mu.Unlock()

	if _, err := m.Create(ctx, "manual"); err != nil {
		t.Fatalf("a failed copy must not fail the backup: %v", err)
	}
	for end := time.Now().Add(10 * time.Second); m.OffsiteStatus().Error == "" && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
	}
	if st := m.OffsiteStatus(); !strings.Contains(st.Error, "503 SlowDown") || st.LastName != second.Name {
		t.Errorf("status = %+v", st)
	}
}
