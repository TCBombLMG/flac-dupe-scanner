# Build the Navidrome plugin (.ndp) and the desktop scanner.
# Requires: TinyGo (https://tinygo.org) + Go. Clone Navidrome next to this
# folder first so the PDK replace directive in plugin/go.mod resolves:
#   git clone https://github.com/navidrome/navidrome ../navidrome
$ErrorActionPreference = "Stop"

if (-not (Get-Command tinygo -ErrorAction SilentlyContinue)) {
    throw "tinygo not found on PATH. Install it from https://tinygo.org/getting-started/install/ then re-run."
}
if (-not (Test-Path ..\navidrome\plugins\pdk\go)) {
    throw "Navidrome sources not found at ..\navidrome. Run: git clone https://github.com/navidrome/navidrome ../navidrome"
}

Push-Location plugin
try {
    # Resolve the local Navidrome PDK (replace directive) into go.sum.
    go mod tidy
    tinygo build -o plugin.wasm -target wasip1 -buildmode=c-shared .
    $ndp = Join-Path $PWD ..\flac-duplicate-finder.ndp
    $zip = Join-Path $PWD ..\flac-duplicate-finder.zip
    if (Test-Path $ndp) { Remove-Item $ndp -Force }
    if (Test-Path $zip) { Remove-Item $zip -Force }
    # PowerShell's Compress-Archive only accepts .zip destinations, so
    # zip first and rename — an .ndp is just a zip archive.
    Compress-Archive -Path manifest.json, plugin.wasm -DestinationPath $zip -Force
    Move-Item $zip $ndp -Force
} finally { Pop-Location }

Push-Location scanner
try {
    if (-not (Get-Command go -ErrorAction SilentlyContinue)) { throw "go not found on PATH." }
    go build -o ..\flac-dedupe-scanner.exe .
    go test ./...
} finally { Pop-Location }

Write-Host "`nDone:"
Write-Host "  Plugin : flac-duplicate-finder.ndp  -> copy into Navidrome's plugins folder"
Write-Host "  Scanner: flac-dedupe-scanner.exe    -> run against your music folder directly"
