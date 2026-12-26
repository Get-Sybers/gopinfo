// Package toolkit holds the small, behaviour-identical primitives the
// batch runtimes share (gopinfo/framework and gopinfo/batch): the environment-name
// derivation, the framework boolean spellings, the writable-dir probe, and the
// item-path -> output-folder-name fold. Keeping them here means the two runtimes
// (which diverge in their record-writer contract) still share one copy of the
// parts that are the same.
package toolkit

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Prefix derives the SCREAMING_SNAKE_CASE variable prefix from a tool name.
func Prefix(tool string) string {
	return strings.ToUpper(strings.ReplaceAll(tool, "-", "_"))
}

// ParseBool accepts the framework's boolean spellings: 1/true/yes/on and
// 0/false/no/off (case-insensitive; empty is false).
func ParseBool(s string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "yes", "on":
		return true, nil
	case "", "0", "false", "no", "off":
		return false, nil
	}
	return false, fmt.Errorf("not a boolean (1/true/yes/on or 0/false/no/off): %q", s)
}

// EnsureWritableDir creates dir if needed and proves it is writable by
// creating and removing a probe file.
func EnsureWritableDir(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".probe-*")
	if err != nil {
		return fmt.Errorf("not writable: %w", err)
	}
	name := f.Name()
	if err := f.Close(); err != nil {
		os.Remove(name)
		return fmt.Errorf("not writable: %w", err)
	}
	return os.Remove(name)
}

// FoldName derives the per-item output folder name from the item's path
// relative to the input root: path separators, whitespace and ':' fold to '_';
// every other character is kept. An over-long name is truncated and suffixed
// with a short hash. Two items can fold to one name: FoldNames names all items
// of a run so that none share a folder.
func FoldName(root, item string) string {
	rel, err := filepath.Rel(root, item)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		rel = filepath.Base(item)
	}
	rel = filepath.ToSlash(rel)
	var b strings.Builder
	for _, r := range rel {
		if r == '/' || r == '\\' || r == ':' || unicode.IsSpace(r) || r == 0 {
			b.WriteByte('_')
		} else {
			b.WriteRune(r)
		}
	}
	name := b.String()
	if name == "" || name == "." || name == ".." {
		name = "item"
	}
	if len(name) > maxName {
		h := fnv.New32a()
		h.Write([]byte(name))
		name = suffixed(name, fmt.Sprintf("%08x", h.Sum32()))
	}
	return name
}

// maxName bounds the name of an output folder, in bytes.
const maxName = 200

// suffixed appends "-" and suffix to name, cut before a character so that both
// fit in maxName.
func suffixed(name, suffix string) string {
	end := maxName - 1 - len(suffix)
	if len(name) <= end {
		return name + "-" + suffix
	}
	for end > 0 && !utf8.RuneStart(name[end]) {
		end--
	}
	return name[:end] + "-" + suffix
}

// FoldNames gives every item its output folder name: FoldName, and a hash of
// its path behind it where another item folds to the same one.
func FoldNames(root string, items []string) map[string]string {
	names := make(map[string]string, len(items))
	for _, item := range items {
		names[item] = FoldName(root, item)
	}
	SeparateNames(root, names)
	return names
}

// SeparateNames changes names, which maps items to output folders, until no two
// items share one: each that does gets a hash of its path below root. In a
// shared folder the second item would count as done, and whoever made the
// evidence could keep a file from being looked at by the name of another.
func SeparateNames(root string, names map[string]string) {
	// again until none meet: an item can be called what another becomes
	for shared := Namesakes(names); len(shared) > 0; shared = Namesakes(names) {
		for _, item := range shared {
			sum := sha256.Sum256([]byte(strings.TrimPrefix(item, root)))
			names[item] = suffixed(names[item], hex.EncodeToString(sum[:16]))
		}
	}
}

// Namesakes returns the items whose name another item has as well.
func Namesakes(names map[string]string) []string {
	owners := make(map[string][]string, len(names))
	for item, name := range names {
		owners[name] = append(owners[name], item)
	}
	var out []string
	for _, items := range owners {
		if len(items) > 1 {
			out = append(out, items...)
		}
	}
	return out
}
