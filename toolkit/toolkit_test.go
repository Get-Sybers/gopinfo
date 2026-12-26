package toolkit

import (
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestPrefix(t *testing.T) {
	for in, want := range map[string]string{
		"window-licker": "WINDOW_LICKER",
		"gomft":         "GOMFT",
		"da-emon-hunt":  "DA_EMON_HUNT",
	} {
		if got := Prefix(in); got != want {
			t.Errorf("Prefix(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseBool(t *testing.T) {
	tru := []string{"1", "true", "TRUE", "Yes", " on ", "On"}
	fls := []string{"", "0", "false", "No", "off", "  "}
	for _, s := range tru {
		got, err := ParseBool(s)
		if err != nil || !got {
			t.Errorf("ParseBool(%q) = %v, %v; want true, nil", s, got, err)
		}
	}
	for _, s := range fls {
		got, err := ParseBool(s)
		if err != nil || got {
			t.Errorf("ParseBool(%q) = %v, %v; want false, nil", s, got, err)
		}
	}
	if _, err := ParseBool("maybe"); err == nil {
		t.Error("ParseBool(\"maybe\") should error")
	}
}

func TestFoldName(t *testing.T) {
	cases := map[[2]string]string{
		{"/in", "/in/a/b/$MFT"}:          "a_b_$MFT",
		{"/in", "/in/C:/Windows/x.evtx"}: "C__Windows_x.evtx",
		{"/in", "/in/with space.pf"}:     "with_space.pf",
		{"/in", "/in/top.lnk"}:           "top.lnk",
		{"/in", "/in/sub dir/b:c.txt"}:   "sub_dir_b_c.txt",
		{"/in", "/in/a.txt"}:             "a.txt",
		// an item outside the root folds its base name
		{"/in", "/elsewhere/x"}: "x",
		{"/in", "/other/e.bin"}: "e.bin",
	}
	for k, want := range cases {
		if got := FoldName(k[0], k[1]); got != want {
			t.Errorf("FoldName(%q, %q) = %q, want %q", k[0], k[1], got, want)
		}
	}
	// an over-long name is truncated and hash-suffixed so it stays unique
	long := "/in/" + strings.Repeat("n", 300)
	if got := FoldName("/in", long); len(got) > 200 {
		t.Errorf("over-long name not truncated: %d chars", len(got))
	}
}

// TestFoldNames: no two items share a folder, an item alone keeps its plain
// name, and the hash is the one that DeezzDetections and the other tools give.
func TestFoldNames(t *testing.T) {
	names := FoldNames("/in", []string{"/in/a b", "/in/a_b", "/in/sub/c.raw", "/in/plain"})
	if names["/in/plain"] != "plain" || names["/in/sub/c.raw"] != "sub_c.raw" {
		t.Errorf("an item whose name is its own must keep it: %v", names)
	}
	for item, path := range map[string]string{"/in/a b": "/a b", "/in/a_b": "/a_b"} {
		sum := sha256.Sum256([]byte(path))
		if want := "a_b-" + hex.EncodeToString(sum[:16]); names[item] != want {
			t.Errorf("%s = %q, want %q", item, names[item], want)
		}
	}

	// an item that is called what another one becomes
	sum := sha256.Sum256([]byte("/a b"))
	taken := "/in/a_b-" + hex.EncodeToString(sum[:16])
	names = FoldNames("/in", []string{"/in/a b", "/in/a_b", taken})
	if left := Namesakes(names); len(left) > 0 {
		t.Errorf("still shared: %v in %v", left, names)
	}
}

// TestFoldNameKeepsCharactersWhole: a long name is cut before a character, or
// the summary line, which is JSON, would name another folder.
func TestFoldNameKeepsCharactersWhole(t *testing.T) {
	for shift := range 4 {
		name := FoldName("/in", "/in/"+strings.Repeat("a", shift)+strings.Repeat("é", 200))
		if !utf8.ValidString(name) || len(name) > 200 {
			t.Errorf("shift %d: %d bytes, valid %v: %q", shift, len(name), utf8.ValidString(name), name)
		}
	}
	if got := FoldName("/in", "/in/..x/a"); got != "..x_a" {
		t.Errorf("a folder whose name starts with two dots lies in the root: %q", got)
	}
}

// FuzzFoldNames: whatever the evidence is called, each item has a folder of its
// own, directly below the output root, and the same one in every run.
func FuzzFoldNames(f *testing.F) {
	f.Add("a b\na_b")
	f.Add("a/b\na_b\na b\na:b")
	f.Add("..\n.\n..x/a\n..x_a")
	f.Add(strings.Repeat("é", 150) + "\n" + strings.Repeat("é", 151))
	f.Fuzz(func(t *testing.T, list string) {
		if len(list) > 1024 {
			t.Skip()
		}
		seen := map[string]bool{}
		var items []string
		for _, name := range strings.Split(list, "\n") {
			if item := filepath.Join("/in", name); strings.HasPrefix(item, "/in/") && !seen[item] {
				seen[item] = true
				items = append(items, item)
			}
		}
		names := FoldNames("/in", items)
		folders := map[string]string{}
		for _, item := range items {
			folder := names[item]
			if other, taken := folders[folder]; taken {
				t.Fatalf("%q and %q share the folder %q", item, other, folder)
			}
			folders[folder] = item
			if filepath.Dir(filepath.Join("/out", folder)) != "/out" || folder == "" || len(folder) > 200 {
				t.Fatalf("%q has the folder %q", item, folder)
			}
		}
		slices.Reverse(items)
		if again := FoldNames("/in", items); !maps.Equal(names, again) {
			t.Fatalf("another order gives other names: %v and %v", names, again)
		}
	})
}

func TestEnsureWritableDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "created", "nested")
	if err := EnsureWritableDir(dir); err != nil {
		t.Fatalf("EnsureWritableDir(new dir): %v", err)
	}
	// the probe file must be cleaned up, leaving the directory empty
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(ents) != 0 {
		t.Errorf("probe file left behind: %v", ents)
	}
	// a path under a plain file cannot be made a directory
	f := filepath.Join(t.TempDir(), "afile")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := EnsureWritableDir(filepath.Join(f, "under")); err == nil {
		t.Error("EnsureWritableDir under a file should fail")
	}
}
