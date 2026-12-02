param([ValidateSet('windows', 'linux')][string]$TargetOS = 'windows')
$ErrorActionPreference = 'Stop'
Set-Location (Split-Path $PSScriptRoot)
$env:GOWORK = 'off'
$env:GOOS = go env GOHOSTOS
$env:GOARCH = go env GOHOSTARCH
$pluginFlags = go run -mod=readonly ./scripts/pluginversions
if ($LASTEXITCODE) { throw 'Cannot resolve plugin versions' }
$env:GOOS = $TargetOS
$env:GOARCH = 'amd64'
$env:CGO_ENABLED = '0'
$suffix = if ($TargetOS -eq 'windows') { '.exe' } else { '' }
$repositoryRoot = (Get-Location).Path
$outputRoot = [System.IO.Path]::GetFullPath((Join-Path $repositoryRoot "build/$TargetOS"))
foreach ($directory in @((Join-Path $repositoryRoot 'build'), $outputRoot, (Join-Path $outputRoot 'plugins'))) {
    if ((Test-Path -LiteralPath $directory) -and ((Get-Item -LiteralPath $directory).Attributes -band [System.IO.FileAttributes]::ReparsePoint)) {
        throw "Build output must not be a link: $directory"
    }
}
$env:GOOS = 'wasip1'
$env:GOARCH = 'wasm'
$modulePath = Join-Path $outputRoot 'plugins/musicfs.plugin.source.localfiles.wasm'
go build -mod=readonly -trimpath "-ldflags=$pluginFlags" -o $modulePath ./plugins/source/localfiles/cmd/musicfs-plugin-local
if ($LASTEXITCODE) { throw 'Failed to build the Local Files sandbox' }
$digest = (Get-FileHash -LiteralPath $modulePath -Algorithm SHA256).Hash.ToLowerInvariant()
$pluginFlags += " -X github.com/fnMrRice/MusicFS-server/sdk/bundledplugin.LocalFilesWasmSHA256=$digest"
$env:GOOS = $TargetOS
$env:GOARCH = 'amd64'
go build -mod=readonly -trimpath "-ldflags=$pluginFlags" -o "$outputRoot/musicfs$suffix" ./src/app/musicfs
if ($LASTEXITCODE) { throw 'Failed to build MusicFS' }
