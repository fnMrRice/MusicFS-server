package config_test

import (
	"strings"
	"testing"
)

func TestOnlineInstanceOwnerConfiguration(t *testing.T) {
	const onlineYAML = `plugins:
  - pluginId: musicfs.plugin.source.netease
    enabled: false
    instances:
      - instanceId: 3bdd4699-d687-43f4-a96f-1ff50d5b2cce
        config: {}
`
	raw := strings.Replace(minimalYAML+onlineYAML, "        config: {}", "        ownerUserId: previous-owner\n        config: {}", 1)
	if _, err := parse(t, raw); err != nil {
		t.Fatal("old instance owner blocked startup", err)
	}
}
