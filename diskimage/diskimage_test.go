package diskimage

import (
	"strings"
	"testing"
)

func TestIsImageItem(t *testing.T) {
	cases := map[string]bool{
		"/in/disk.e01":       true,
		"/in/image.vmdk":     true,
		"/in/disk-flat.vmdk": false, // a VMDK extent is part of another item
		"/in/set.e02":        false, // an EWF continuation segment
		"/in/notes.txt":      false,
	}
	for path, want := range cases {
		if got := IsImageItem(path); got != want {
			t.Errorf("IsImageItem(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestImageItemName(t *testing.T) {
	if got := ImageItemName("/in", "/in/VM files/disk 1.vmdk"); got != "VM_files_disk_1.vmdk" {
		t.Errorf("ImageItemName = %q, want VM_files_disk_1.vmdk", got)
	}
	if got := ImageItemName("/in", "/in/plain.e01"); got != "plain.e01" {
		t.Errorf("ImageItemName = %q, want plain.e01", got)
	}
}

// TestImageItemNames: an image cannot hide behind another one's folder, and is
// named the same whether the run is over one of them or over all.
func TestImageItemNames(t *testing.T) {
	names := ImageItemNames("/in", []string{"/in/disk 1.raw", "/in/disk_1.raw", "/in/c.raw"})
	if names["/in/c.raw"] != "c.raw" {
		t.Errorf("an image whose name is its own must keep it: %v", names)
	}
	first, second := names["/in/disk 1.raw"], names["/in/disk_1.raw"]
	if first == second || !strings.HasPrefix(first, "disk_1.raw-") || !strings.HasPrefix(second, "disk_1.raw-") {
		t.Errorf("two images share a folder: %v", names)
	}
}
