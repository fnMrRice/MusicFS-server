package pluginproto_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
)

func TestDirectoryListPreservesOrderAndMergesDuplicateRoots(t *testing.T) {
	d := pluginproto.SettingDeclaration{Type: "directoryList"}
	input := []pluginproto.DirectoryRoot{{ID: "live", Path: "/music/现场"}, {ID: "archive", Path: "/music/archive"}, {ID: "live", Path: "/music/现场"}}
	body, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	var decoded []any
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatal(err)
	}
	for _, value := range []any{input, decoded} {
		got, ok := d.NormalizeValue(value)
		if !ok || !reflect.DeepEqual(got, input[:2]) {
			t.Fatalf("unexpected directory list: %v", got)
		}
	}
	for _, empty := range []any{[]any{}, []pluginproto.DirectoryRoot{}} {
		got, ok := d.NormalizeValue(empty)
		if !ok || !reflect.DeepEqual(got, []pluginproto.DirectoryRoot{}) {
			t.Fatalf("unexpected empty list: %v", got)
		}
	}
}

func TestDirectoryListRejectsMalformedValuesAndConflicts(t *testing.T) {
	d := pluginproto.SettingDeclaration{Type: "directoryList"}
	for _, body := range []string{`null`, `["/library"]`, `[{"id":"library"}]`,
		`[{"id":"library","path":"/music","unknown":true}]`, `[{"id":"library","path":true}]`,
		`[{"id":"library","path":"  "}]`, `[{"id":"../music","path":"/music"}]`,
		`[{"id":"library","path":"/music"},{"id":"library","path":"/other"}]`} {
		var value any
		if err := json.Unmarshal([]byte(body), &value); err != nil {
			t.Fatal(err)
		}
		if d.ValidValue(value) {
			t.Fatalf("accepted invalid directory list: %s", body)
		}
	}
	roots := make([]pluginproto.DirectoryRoot, 64)
	for i := range roots {
		roots[i] = pluginproto.DirectoryRoot{ID: fmt.Sprintf("library_%d", i), Path: "/music"}
	}
	if !d.ValidValue(append(roots, roots[0])) || d.ValidValue(append(roots, pluginproto.DirectoryRoot{ID: "extra", Path: "/music"})) {
		t.Fatal("incorrect limit on unique directory IDs")
	}
}
