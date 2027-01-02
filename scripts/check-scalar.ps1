[CmdletBinding()]
param()

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

[xml]$page = Get-Content -LiteralPath "$PSScriptRoot/../docs/scalar.html" -Raw
$scripts = $page.SelectNodes('//script[contains(@src, "@scalar/api-reference")]')
if ($scripts.Count -ne 1) {
    throw 'Expected one Scalar script in docs/scalar.html.'
}
$url = $scripts[0].GetAttribute('src')
if ($url -cnotmatch '^https://cdn\.jsdelivr\.net/npm/@scalar/api-reference@[0-9]+\.[0-9]+\.[0-9]+/dist/browser/standalone\.js$') {
    throw "Expected an exact Scalar version and standalone.js path on jsDelivr. Found $url"
}

$expected = $scripts[0].GetAttribute('integrity')
$response = Invoke-WebRequest -Uri $url -TimeoutSec 30
$bytes = $response.RawContentStream.ToArray()
$actual = 'sha384-' + [Convert]::ToBase64String([Security.Cryptography.SHA384]::HashData($bytes))
if ($actual -cne $expected) {
    throw "Scalar integrity mismatch for $url`nExpected $expected`nReceived $actual"
}
"Verified $url`n$actual"
