[CmdletBinding()]
param(
    [ValidateNotNullOrEmpty()]
    [string]$OutputDirectory = 'docs'
)

$ErrorActionPreference = 'Stop'
Push-Location (Split-Path $PSScriptRoot -Parent)
try {
    & go run github.com/swaggo/swag/cmd/swag@v1.16.6 init --parseFuncBody -g router.go -o $OutputDirectory --outputTypes json,yaml
    if ($LASTEXITCODE -ne 0) { throw 'Swagger generation failed' }
}
finally {
    Pop-Location
}
