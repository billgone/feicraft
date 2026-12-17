param(
    [ValidateSet("windows", "darwin", "linux", "all")]
    [string]$Platform = "windows"
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $MyInvocation.MyCommand.Path
Push-Location $root
try {
    $env:CGO_ENABLED = "0"
    $env:GOPROXY = "https://goproxy.cn,direct"

    function Build-Target([string]$GOOS, [string]$GOARCH, [string]$Name) {
        $output = Join-Path $root "bin/$Name"
        New-Item -ItemType Directory -Force -Path $output | Out-Null
        $env:GOOS = $GOOS
        $env:GOARCH = $GOARCH
        & go build -mod=vendor -trimpath -tags mygo_noinspector -ldflags "-s -w" -o "$output/" ./cmd/feicraft
        if ($LASTEXITCODE -ne 0) {
            throw "Build failed for $GOOS/$GOARCH"
        }
    }

    switch ($Platform) {
        "windows" { Build-Target "windows" "amd64" "windows-amd64" }
        "darwin" { Build-Target "darwin" "arm64" "darwin-arm64" }
        "linux" { Build-Target "linux" "amd64" "linux-amd64" }
        "all" {
            Build-Target "windows" "amd64" "windows-amd64"
            Build-Target "darwin" "arm64" "darwin-arm64"
            Build-Target "linux" "amd64" "linux-amd64"
        }
    }
}
finally {
    Pop-Location
}
