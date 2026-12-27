# Builds both editions: dist\xiaomi-cameras.exe (full) and
# dist\xiaomi-cameras-light.exe. Needs Go 1.26 or newer (https://go.dev/dl).
$ErrorActionPreference = 'Stop'
Push-Location (Join-Path $PSScriptRoot '..')
try {
    foreach ($edition in @(@{ Tags = 'full'; File = 'xiaomi-cameras.exe' }, @{ Tags = 'light'; File = 'xiaomi-cameras-light.exe' })) {
        go vet -tags $edition.Tags ./...
        if ($LASTEXITCODE) { throw "go vet failed ($($edition.Tags))" }
        go test -tags $edition.Tags ./...
        if ($LASTEXITCODE) { throw "tests failed ($($edition.Tags))" }
        go build -tags $edition.Tags -trimpath -ldflags '-s -w -H windowsgui' -o "dist\$($edition.File)" .\cmd\xiaomi-cameras
        if ($LASTEXITCODE) { throw "build failed ($($edition.Tags))" }
    }
} finally { Pop-Location }
