package api_test

import (
	"testing"

	"github.com/fnMrRice/MusicFS-server/src/library/music"
	"github.com/fnMrRice/MusicFS-server/src/library/workpackages"
)

func TestIgnoredWorkPackageSourceCanOnlyBeRecoveredFromIgnoredMusic(t *testing.T) {
	f := newPackageCatalogHTTP(t)
	f.server.RegisterMusicLibrary(f.store)
	pkg := f.importCopy(t, "asmr-only", "asmr", "directory")
	var audio workpackages.Node
	for _, n := range pkg.Nodes {
		if n.Kind == "audio" {
			audio = n
			break
		}
	}
	if audio.SourceTrackID == "" {
		t.Fatal("missing imported source")
	}
	sourcePath := "/library/sources/" + audio.SourceTrackID + "/ignored"
	packagesPath := "/works/" + pkg.WorkID + "/packages"
	f.call(t, "PUT", sourcePath, map[string]bool{"ignored": true}, "ignore-package-source", 204, "", nil)
	checkPackage := func(hidden bool) {
		t.Helper()
		var page struct{ Items []workpackages.Package }
		f.call(t, "GET", packagesPath, nil, "", 200, "WorkPackages", &page)
		if len(page.Items) != 1 {
			t.Fatalf("unexpected package count: %d", len(page.Items))
		}
		nodes := page.Items[0].Nodes
		for _, n := range nodes {
			if n.ID == audio.ID && hidden {
				t.Fatal("ignored audio node still visible")
			}
			if n.ID == audio.ID && n.SourceTrackID == audio.SourceTrackID && n.Track != nil {
				return
			}
		}
		if !hidden || len(nodes) != len(pkg.Nodes)-1 {
			t.Fatalf("unexpected visible package nodes: %+v", nodes)
		}
	}
	checkPackage(true)
	f.call(t, "GET", "/source-tracks/"+audio.SourceTrackID, nil, "", 404, "Error", nil)
	var ignored music.TrackPage
	f.call(t, "GET", "/library/tracks?ignoredOnly=true", nil, "", 200, "", &ignored)
	if len(ignored.Items) != 1 || ignored.Items[0].SelectedSource == nil || ignored.Items[0].SelectedSource.ID != audio.SourceTrackID {
		t.Fatalf("work-only source missing from ignored music: %+v", ignored.Items)
	}
	f.call(t, "PUT", sourcePath, map[string]bool{"ignored": false}, "restore-package-source", 204, "", nil)
	checkPackage(false)
	f.call(t, "GET", "/library/tracks?ignoredOnly=true", nil, "", 200, "", &ignored)
	if len(ignored.Items) != 0 {
		t.Fatal("restored source remains in ignored music")
	}
}
