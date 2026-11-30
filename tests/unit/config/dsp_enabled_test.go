package config_test

import "testing"

func TestLegacyPlaybackSettingsAreDiscarded(t *testing.T) {
	raw := minimalYAML + "sessionTtlSeconds: 3600\naudioChannels: {enabled: true, outputLayout: '7.1'}\naudioDSP: {enabled: true, chain: [{name: reverb, version: 1}]}\n"
	doc, err := parse(t, raw)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Config.AudioDSP.Enabled || len(doc.Config.AudioDSP.Chain) > 0 || doc.Config.AudioChannels.Enabled {
		t.Fatal("old server settings activated audio effects")
	}
}
