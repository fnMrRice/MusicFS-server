package main

const localWasm = "plugins/musicfs.plugin.source.localfiles.wasm"

type releaseProgram struct {
	name, moduleDir, packagePath string
}

type sourceModule struct {
	Path      string `json:"path"`
	Directory string `json:"directory"`
}

var sourceModules = []sourceModule{
	{Path: "github.com/fnMrRice/MusicFS-server", Directory: "."},
	{Path: "github.com/fnMrRice/MusicFS-server/sdk", Directory: "sdk"},
	{Path: "github.com/fnMrRice/MusicFS-server/plugins/resource/httpfile", Directory: "plugins/resource/httpfile"},
	{Path: "github.com/fnMrRice/MusicFS-server/plugins/source/online", Directory: "plugins/source/online"},
}

var releasePrograms = []releaseProgram{{"musicfs", ".", "./src/app/musicfs"}}

func (b builder) programs() []releaseProgram { return releasePrograms }

func (b builder) programNames() []string {
	result := make([]string, 0, len(b.programs()))
	for _, program := range b.programs() {
		result = append(result, program.name)
	}
	return append(result, localWasm)
}
