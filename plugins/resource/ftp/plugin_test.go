package ftp

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/resource"
	client "github.com/jlaffaye/ftp"
)

// 此处只验证第三方库返回的条目如何通过资源 SDK 过滤和翻页。
type listingFixture []entryInfo

func (d listingFixture) Open(name string) (fs.File, error) {
	if name != "." {
		return nil, fs.ErrNotExist
	}
	f := &file{session: &session{ctx: context.Background()}, info: entryInfo{client.Entry{Type: client.EntryTypeFolder}}, pending: d, listed: true}
	return listingHandle{f}, nil
}

type listingHandle struct{ *file }

func (listingHandle) Close() error { return nil }

func TestFTPResourceListing(t *testing.T) {
	rows, err := directoryEntries([]*client.Entry{
		{Name: ".", Type: client.EntryTypeFolder}, {Name: "..", Type: client.EntryTypeFolder},
		{Name: "Disc [1]", Type: client.EntryTypeFolder}, {Name: "art.jpg", Type: client.EntryTypeFile, Size: 235},
		{Name: "empty.bin", Type: client.EntryTypeFile}, {Name: "alias", Type: client.EntryTypeLink},
	})
	if err != nil {
		t.Fatal(err)
	}
	for kind, want := range map[string]map[string]int64{
		"all":       {"Disc [1]": -1, "art.jpg": 235, "empty.bin": 0},
		"directory": {"Disc [1]": -1},
		"file":      {"art.jpg": 235, "empty.bin": 0},
	} {
		found := make(map[string]int64)
		for offset := 0; ; {
			page, err := resource.List(t.Context(), listingFixture(rows), ".", kind, offset, 1)
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range page.Entries {
				n := int64(-1)
				if item.SizeBytes != nil {
					n = *item.SizeBytes
				}
				found[item.Name] = n
			}
			if page.NextOffset == nil {
				break
			}
			if *page.NextOffset != offset+1 || *page.NextOffset > len(rows) {
				t.Fatalf("invalid page offset %d", *page.NextOffset)
			}
			offset = *page.NextOffset
		}
		if !maps.Equal(found, want) {
			t.Errorf("list %s: got %v, want %v", kind, found, want)
		}
	}
	for _, name := range []string{"../outside", "a/b", "no\r\nname"} {
		if _, err := directoryEntries([]*client.Entry{{Name: name}}); !errors.Is(err, fs.ErrInvalid) {
			t.Fatalf("invalid entry accepted: %q", name)
		}
	}
}

func TestFTPLocationValidation(t *testing.T) {
	base := resource.Location{Host: "ftp.example.test", Protocol: "ftp", Root: "/Music"}
	if err := (Plugin{}).ValidateLocation(base); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*resource.Location){
		func(l *resource.Location) { l.Port = -1 },
		func(l *resource.Location) { l.Host += "/share" },
		func(l *resource.Location) { l.Root = "/pub/../private" },
		func(l *resource.Location) { l.Root = "relative" },
		func(l *resource.Location) { l.PasswordEnv = "MUSICFS_FTP_SECRET" },
		func(l *resource.Location) { l.Username = "name\ncommand" },
		func(l *resource.Location) { l.Domain = "DOMAIN" },
	} {
		l := base
		mutate(&l)
		if err := (Plugin{}).ValidateLocation(l); err == nil {
			t.Fatalf("invalid FTP config accepted: %+v", l)
		}
	}
	for _, dir := range []string{"../escape", "/abs", "bad\\path"} {
		if _, err := (Plugin{}).OpenRoot(t.Context(), base, dir); !errors.Is(err, fs.ErrInvalid) {
			t.Errorf("invalid directory %q: %v", dir, err)
		}
	}
}
