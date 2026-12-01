package pluginproto_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
)

func TestPermissionDeclarationDefaultsAndSuffix(t *testing.T) {
	raw := []byte(`{"provides":[{"name":"resource","children":[{"name":"read","description":{"common":"Read","zh_CN":"读取"}}]}],"requires":["resource.directory.*",{"name":"database.read"},{"name":"network.http","required":false}]}`)
	var p pluginproto.PermissionDeclaration
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	if !p.Requires[0].Required || !p.Requires[1].Required || p.Requires[2].Required {
		t.Fatal("incorrect required flags")
	}
	if !p.Requires[0].Matches("resource.directory.list") || p.Requires[0].Matches("resource.directoryX.list") {
		t.Fatal("incorrect namespace match")
	}
	var again pluginproto.PermissionDeclaration
	b, err := json.Marshal(p)
	if err != nil || json.Unmarshal(b, &again) != nil || again.Provides[0].Children[0].Description["zh_CN"] != "读取" {
		t.Fatal("permission description lost")
	}
	for _, name := range []string{"resource.*.read", "*.read", "resource.**", "*"} {
		p.Requires[0].Name = name
		if p.Validate() == nil {
			t.Errorf("accepted %q", name)
		}
	}
	if json.Unmarshal([]byte(`{"name":"network.http","required":null}`), &p.Requires[0]) == nil {
		t.Fatal("accepted null required flag")
	}
}

func TestMultiselectionNormalizesDefaultsAndInputs(t *testing.T) {
	f := pluginproto.SettingDeclaration{ID: "display.views", Type: "multiselection", Name: map[string]string{"common": "Views"}, Description: map[string]string{"common": "Visible views"}, Selections: []string{"a", "b"}, Default: []string{"b", "a", "b"}}
	o := pluginproto.IdentityOptions{Preference: []pluginproto.SettingDeclaration{f}}
	if err := o.Validate(); err != nil {
		t.Fatal(err)
	}
	expected := []string{"b", "a"}
	if !reflect.DeepEqual(o.Clone().Preference[0].Default, expected) {
		t.Fatal("default not normalized")
	}
	got, ok := f.NormalizeValue([]any{"b", "b", "a"})
	if !ok || !reflect.DeepEqual(got, expected) {
		t.Fatal(got)
	}
	if _, ok = f.NormalizeValue([]string{"c"}); ok {
		t.Fatal("accepted unknown selection")
	}
	o.Configuration = []pluginproto.SettingDeclaration{f}
	if o.Validate() == nil {
		t.Fatal("accepted duplicate ID across preference and configuration")
	}
}
