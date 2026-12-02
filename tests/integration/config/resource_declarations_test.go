package config_test

import (
	"context"
	"reflect"
	"testing"

	resourceplugins "github.com/fnMrRice/MusicFS-server/plugins/resource"
	"github.com/fnMrRice/MusicFS-server/plugins/resource/local"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugincontrol"
)

func TestResourceManagementUsesReaderDeclaration(t *testing.T) {
	manager, err := plugincontrol.New(context.Background(), config.Config{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	public := map[string]*pluginproto.PluginIdentity{}
	for _, item := range manager.Snapshot().Items {
		public[item.Plugin.ID] = item.Plugin
	}
	for _, reader := range resourceplugins.Builtins() {
		identity := reader.Identity()
		if err := identity.Validate(reader.Descriptor().ID); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(public[identity.ID], identity) {
			t.Fatalf("management changed declaration for %s", identity.ID)
		}
		var leaves = map[string]bool{}
		var visit func(string, []pluginproto.PermissionNode)
		visit = func(prefix string, nodes []pluginproto.PermissionNode) {
			for _, node := range nodes {
				if node.Description["common"] == "" || node.Description["zh_CN"] == "" {
					t.Fatalf("missing permission translation for %s.%s", prefix, node.Name)
				}
				if len(node.Children) == 0 {
					leaves[prefix+node.Name] = true
				} else {
					visit(prefix+node.Name+".", node.Children)
				}
			}
		}
		visit("", identity.Permission.Provides)
		if !leaves["resource.file.read"] || leaves["resource.file.write"] != (identity.ID == local.PluginID) || leaves["resource.directory.list"] != (identity.ID != "musicfs.resource.http") {
			t.Fatalf("incorrect provided operations for %s: %v", identity.ID, leaves)
		}
		if identity.ID == local.PluginID && (len(identity.Preference) != 2 || identity.Preference[0].ID != "readRoots" || identity.Preference[1].ID != "writeRoots" ||
			identity.Preference[0].Type != "directoryList" || identity.Preference[1].Type != "directoryList") {
			t.Fatalf("missing editable root declarations: %+v", identity.Preference)
		}
	}
}
