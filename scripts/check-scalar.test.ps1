$ErrorActionPreference = 'Stop'

# Exercise the real page with a known digest and binary response, entirely offline.
[xml]$fixture = Get-Content -LiteralPath "$PSScriptRoot/../docs/scalar.html" -Raw
$tag = $fixture.SelectSingleNode('//script[@src]')
$digest = 'sha384-QA6x0ar4myd9ZLFIkBchXdHhJJhvG3wFfThIbQEE9jA5DKftk6hqOFC+N9FKi+WZ'
function Get-Content {
    param($LiteralPath, [switch]$Raw)
    $fixture.OuterXml
}
function Invoke-WebRequest {
    param($Uri, $TimeoutSec)
    if ($Uri -cne $tag.GetAttribute('src')) { throw "Unexpected URL $Uri" }
    [pscustomobject]@{ RawContentStream = [IO.MemoryStream]::new([byte[]](0, 255, 13, 10)) }
}

$tag.SetAttribute('integrity', $digest)
& "$PSScriptRoot/check-scalar.ps1" | Out-Null
$tag.SetAttribute('integrity', $digest.Replace('QA6', 'qA6'))
try {
    & "$PSScriptRoot/check-scalar.ps1"
    throw 'Accepted a case change in the Base64 digest.'
}
catch {
    if ($_.Exception.Message -notlike 'Scalar integrity mismatch*') { throw }
}
