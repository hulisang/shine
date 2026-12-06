param(
    [string]$Out = "build",
    [string]$Arch = "amd64",
    [string[]]$Format = @("zip", "nsis"),
    [switch]$SkipGeodata,
    [string]$GeodataDir = "",
    [string]$FeedBaseURL = "",
    [string]$FeedNotes = "",
    [string]$FeedKey = "",
    [string]$FeedChannel = "stable",
    [string]$FeedValidFor = "2160h"
)

$ErrorActionPreference = "Stop"
Push-Location (Join-Path $PSScriptRoot "..")
try {
    # Add standard NSIS install paths to PATH when makensis is installed there.
    foreach ($nsisDir in @("C:\Program Files (x86)\NSIS", "C:\Program Files\NSIS")) {
        if ((Test-Path (Join-Path $nsisDir "makensis.exe")) -and ($env:PATH -notlike "*$nsisDir*")) {
            $env:PATH = "$nsisDir;$env:PATH"
        }
    }

    $argsList = @(
        "run", "./cmd/prepare-geodata",
        "-out", $Out,
        "-arch", $Arch,
        "-format", ($Format -join ",")
    )
    if ($SkipGeodata) { $argsList += "-skip-geodata" }
    if ($GeodataDir)  { $argsList += @("-geodata-dir", $GeodataDir) }
    if ($FeedBaseURL) {
        $argsList += @(
            "-feed-base-url", $FeedBaseURL,
            "-feed-channel", $FeedChannel,
            "-feed-valid-for", $FeedValidFor
        )
        if ($FeedNotes) { $argsList += @("-feed-notes", $FeedNotes) }
        if ($FeedKey)   { $argsList += @("-feed-key", $FeedKey) }
    }

    & go @argsList
    exit $LASTEXITCODE
} finally {
    Pop-Location
}
