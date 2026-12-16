param(
    [string]$Version = 'v0.2.0-rc.1',
    [string]$ProjectPath,
    [switch]$ConfigureHermes
)

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$repo = 'story'
$owner = 'nusapuksic'
$asset = "story-$Version-windows-amd64.zip"
$release = "https://github.com/$owner/$repo/releases/download/$Version"
$installRoot = Join-Path $env:LOCALAPPDATA "Story\$Version"
$download = Join-Path ([IO.Path]::GetTempPath()) ([guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $download -Force | Out-Null
try {
    $zip = Join-Path $download $asset
    $sumsFile = Join-Path $download 'SHA256SUMS.txt'
    Invoke-WebRequest -Uri "$release/$asset" -OutFile $zip
    Invoke-WebRequest -Uri "$release/SHA256SUMS.txt" -OutFile $sumsFile
    $sumLine = Get-Content -LiteralPath $sumsFile | Where-Object { $_ -match "\s+$([regex]::Escape($asset))$" } | Select-Object -First 1
    if (-not $sumLine) { throw "Release checksum list does not contain $asset." }
    $expected = (($sumLine.Trim() -split '\s+')[0]).ToLowerInvariant()
    $actual = (Get-FileHash -LiteralPath $zip -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($expected -notmatch '^[0-9a-f]{64}$' -or $actual -ne $expected) { throw 'Release checksum verification failed.' }

    New-Item -ItemType Directory -Path $installRoot -Force | Out-Null
    Expand-Archive -LiteralPath $zip -DestinationPath $installRoot -Force
    $binary = Join-Path $installRoot 'story.exe'
    if (-not (Test-Path -LiteralPath $binary)) { throw 'Archive did not contain story.exe.' }
    Write-Host "Installed Story $Version at $binary"

    if (-not $ProjectPath) { $ProjectPath = Read-Host 'Absolute path for the Story manuscript project' }
    if (-not [IO.Path]::IsPathFullyQualified($ProjectPath)) { throw 'Project path must be absolute.' }
    if (-not (Test-Path (Join-Path $ProjectPath 'story.toml'))) {
        if ((Test-Path -LiteralPath $ProjectPath) -and (Get-ChildItem -LiteralPath $ProjectPath -Force | Select-Object -First 1)) {
            throw "Project path exists and is not empty: $ProjectPath. Choose an empty folder or an existing Story project."
        }
        & $binary init $ProjectPath
        if ($LASTEXITCODE -ne 0) { throw 'Story project initialization failed.' }
    }

    $configure = $ConfigureHermes.IsPresent
    if (-not $configure) {
        $configure = (Read-Host 'Configure Hermes MCP now? This calls Hermes and may update its config (y/N)') -match '^(y|yes)$'
    }
    if ($configure) {
        $hermes = Get-Command hermes -ErrorAction SilentlyContinue
        if (-not $hermes) { Write-Warning 'Hermes CLI was not found on PATH. Install Hermes, then run the command below.' }
        $arguments = @('mcp', 'add', 'story', '--command', $binary, '--args', '--project', $ProjectPath, 'mcp', 'serve')
        Write-Host 'Hermes will discover Story tools and ask which tools to enable. Review its prompts before accepting.'
        if ($hermes) {
            & $hermes.Source @arguments
            if ($LASTEXITCODE -ne 0) { throw 'Hermes MCP configuration did not complete successfully.' }
        }
        else {
            Write-Host ('Run: hermes ' + ($arguments -join ' '))
        }
    }

    Write-Host "Next: import your manuscript with: `"$binary`" --project `"$ProjectPath`" import md <manuscript.md>"
    Write-Host "Setup guide: https://github.com/$owner/$repo/blob/$Version/integrations/agent/SETUP.md"
} finally {
    Remove-Item -LiteralPath $download -Recurse -Force -ErrorAction SilentlyContinue
}
