package contenttypes_test

import (
	"testing"

	"github.com/fnMrRice/MusicFS-server/plugins/content/asmr"
	"github.com/fnMrRice/MusicFS-server/plugins/content/cdalbum"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/library/contenttypes"
)

func TestPackageOrganizerUsesTrustedSourceBindings(t *testing.T) {
	// 用不同的类型和插件标识验证宿主没有写死 CD 专辑。
	book := contenttypes.Plugin{Descriptor: cdalbum.Descriptor(), History: cdalbum.History,
		Organizer: cdalbum.PackageOrganizer(), DedicatedSource: true}
	book.ID, book.PluginID = "audiobook", "example.content.audiobook"
	shared := contenttypes.Plugin{Descriptor: asmr.Descriptor(), History: asmr.History, Organizer: asmr.PackageOrganizer()}
	registry, err := contenttypes.New(book, shared)
	if err != nil {
		t.Fatal(err)
	}
	books := cdalbum.Identity()
	books.ID = book.PluginID
	book.PluginID, book.DedicatedSource, book.Organizer = "changed", false, nil
	files := &pluginproto.PluginIdentity{ID: "example.files", Types: []string{pluginproto.TypeMusicSource}}
	for _, test := range []struct {
		name, kind string
		source     *pluginproto.PluginIdentity
		allow      bool
	}{
		{"dedicated", "audiobook", books, true},
		{"generic", "asmr", files, true},
		{"other dedicated", "audiobook", cdalbum.Identity(), false},
		{"wrong direction", "audiobook", files, false},
		{"dedicated as generic", "asmr", books, false},
		{"unregistered content source", "asmr", cdalbum.Identity(), false},
		{"undeclared type", "unknown", files, false},
		{"missing source", "asmr", nil, false},
		{"unknown role", "asmr", &pluginproto.PluginIdentity{ID: "example.invalid"}, false},
		{"lost content role", "asmr", &pluginproto.PluginIdentity{ID: books.ID, Types: files.Types}, false},
		{"lost source role", "audiobook", &pluginproto.PluginIdentity{ID: books.ID, Types: []string{pluginproto.TypeContent}}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := registry.OrganizerFor(test.kind, test.source) != nil; got != test.allow {
				t.Fatalf("source accepted = %v, want %v", got, test.allow)
			}
		})
	}
}

func TestContentPluginRequiresDeclaredImplementations(t *testing.T) {
	p := contenttypes.Plugin{Descriptor: asmr.Descriptor()}
	if _, err := contenttypes.New(p); err == nil {
		t.Fatal("missing history factory was accepted")
	}
	p.History, p.DedicatedSource = asmr.History, true
	if _, err := contenttypes.New(p); err == nil {
		t.Fatal("dedicated source without an organizer was accepted")
	}
}
