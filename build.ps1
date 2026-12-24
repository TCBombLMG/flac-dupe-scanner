# Build the FLAC duplicate scanner (.exe) for Windows.
# Requires Go: https://go.dev/dl/
$ErrorActionPreference = "Stop"

if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
    throw "go not found on PATH. Install Go from https://go.dev/dl/ then re-run."
}

go test ./...
if ($LASTEXITCODE -ne 0) { throw "tests failed" }

go build -o flac-dedupe-scanner.exe .
if ($LASTEXITCODE -ne 0) { throw "build failed" }

Write-Host "`nDone: flac-dedupe-scanner.exe"
Write-Host "Try: .\flac-dedupe-scanner.exe --dir D:\Music --report duplicates.json"
