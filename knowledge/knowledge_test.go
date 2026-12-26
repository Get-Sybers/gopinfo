package knowledge

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadAndResolve(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "etc_passwd"), 0o755)
	os.WriteFile(filepath.Join(dir, "etc_passwd", "gousers.jsonl"), []byte(
		`{"RecordType":"account","Username":"root","UID":0}`+"\n"+
			`{"RecordType":"account","Username":"alice","UID":1000}`+"\n"+
			`{"RecordType":"group","GroupName":"sudo","GID":27}`+"\n"), 0o644)
	os.MkdirAll(filepath.Join(dir, "etc_hostname"), 0o755)
	os.WriteFile(filepath.Join(dir, "etc_hostname", "gohost.jsonl"), []byte(
		`{"RecordType":"hostname","Hostname":"web01"}`+"\n"+
			`{"RecordType":"machine_id","MachineID":"0123456789abcdef0123456789abcdef"}`+"\n"+
			`{"RecordType":"timezone","Timezone":"Europe/Berlin"}`+"\n"+
			`{"RecordType":"os_release","PrettyName":"Debian GNU/Linux 13 (trixie)"}`+"\n"+
			`{"RecordType":"fstab_entry","UUID":"9F8E7D6C-1a2b-3c4d-5e6f-708192a3b4c5","MountPoint":"/data"}`+"\n"), 0o644)

	s := Load(dir)
	if s == nil {
		t.Fatal("store not loaded")
	}
	if s.Username("1000") != "alice" || s.Username("0") != "root" || s.Username("9999") != "" {
		t.Fatalf("users: %+v", s.users)
	}
	if s.Groupname("27") != "sudo" {
		t.Fatalf("groups: %+v", s.groups)
	}
	if s.MountPoint("9f8e7d6c-1a2b-3c4d-5e6f-708192a3b4c5") != "/data" {
		t.Fatalf("mounts: %+v", s.mounts)
	}
	h := s.Host()
	if h == nil || h.Hostname != "web01" || h.OS != "Debian GNU/Linux 13 (trixie)" ||
		h.Timezone != "Europe/Berlin" {
		t.Fatalf("host: %+v", h)
	}
	loc := s.Location()
	if loc == nil {
		t.Fatal("zone did not resolve (tzdata embed missing?)")
	}
	// Berlin is UTC+1 in winter: a naive 12:00 local = 11:00Z
	tt := time.Date(2026, 1, 15, 12, 0, 0, 0, loc)
	if tt.UTC().Hour() != 11 {
		t.Fatalf("zone math: %v", tt.UTC())
	}
}

func TestAbsentStore(t *testing.T) {
	if Load("") != nil || Load(filepath.Join(t.TempDir(), "missing")) != nil {
		t.Fatal("absent store must be nil")
	}
	var s *Store
	if s.Username("0") != "" || s.Location() != nil || s.Host() != nil {
		t.Fatal("nil store must resolve nothing")
	}
}

// What the store knows goes onto every record of the image, so no name is long.
func TestNamesAreBounded(t *testing.T) {
	dir, long := t.TempDir(), strings.Repeat("é", 30_000)
	rows := fmt.Sprintf(`{"RecordType":"hostname","Hostname":%[1]q}
{"RecordType":"machine_id","MachineID":%[1]q}
{"RecordType":"timezone","Timezone":%[1]q}
{"RecordType":"os_release","ID":%[1]q,"VersionID":"1"}
{"RecordType":"account","Username":%[1]q,"UID":0}
{"RecordType":"group","GroupName":%[1]q,"GID":0}
`, long)
	if err := os.WriteFile(filepath.Join(dir, "a.jsonl"), []byte(rows), 0o644); err != nil {
		t.Fatal(err)
	}
	s := Load(dir)
	h := s.Host()
	for _, got := range []string{h.Hostname, h.MachineID, h.Timezone, h.OS, s.Username("0"), s.Groupname("0")} {
		if len(got) != maxName-1 || !strings.HasPrefix(long, got) {
			t.Errorf("%d bytes: %.20q", len(got), got)
		}
	}
}
