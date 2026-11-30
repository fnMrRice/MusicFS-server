package httpfile_test

import (
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/plugins/resource/httpfile"
	"github.com/fnMrRice/MusicFS-server/sdk/resource"
)

func TestConfiguredFileScope(t *testing.T) {
	plugin := httpfile.Plugin{}
	valid := resource.Location{Protocol: "https", Root: "https://[::1]:8443/music/track.mp3?token=secret", Username: "music", PasswordEnv: "MUSIC_PASS"}
	if err := plugin.ValidateLocation(valid); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{"http://example.net/song", "https://user@example.net/song", "https://example.net:0/song", "https://example.net:/song", "https://example.net:65536/song", "https://example.net/album/", "https://example.net/album/../song", "https://example.net/album%2Fsong", "https://example.net/song#section"} {
		loc := valid
		loc.Root = root
		err := plugin.ValidateLocation(loc)
		if err == nil || strings.Contains(err.Error(), root) {
			t.Errorf("invalid or disclosed file grant %q: %v", root, err)
		}
	}
}
