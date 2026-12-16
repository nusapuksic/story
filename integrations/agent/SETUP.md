# Set up Story for Hermes

Use this guide to install Story, connect its MCP server, and add the analysis skill to Hermes. The release archive contains the setup files and portable plugin.

## Install Story and connect MCP

A tag push such as `v0.2.0-rc.1` starts the release workflow. After it completes, the Windows release includes `story.exe`, this guide, the installer, and the portable plugin. A local archive in the ignored `dist/` folder is not downloadable; the release must be published first.

From PowerShell, set the release tag you want to install, download that tag's installer, review it, and run it:

```powershell
$version = 'v0.2.0-rc.1'
$script = Join-Path $env:TEMP 'install-story-hermes.ps1'
Invoke-WebRequest "https://raw.githubusercontent.com/nusapuksic/story/$version/integrations/agent/install-hermes.ps1" -OutFile $script
Get-Content $script
& $script -Version $version
```

The installer downloads the pinned Windows archive, verifies its SHA-256 against `SHA256SUMS.txt`, installs it under your user profile, and prompts for a Story project folder. It then asks whether to run Hermes's `mcp add` flow. Hermes discovers Story's tools and lets you choose which ones to enable. Review the project path and Hermes prompts.

To connect an existing Story project, pass its absolute path:

```powershell
& $script -Version $version -ProjectPath 'C:\path\to\your\story-project'
```

The resulting MCP entry points to the installed `story.exe` and selected project path. Its equivalent config is shown below; replace the version and project paths with the values you chose:

```yaml
mcp_servers:
  story:
    command: C:\Users\you\AppData\Local\Story\v0.2.0-rc.1\story.exe
    args:
      - --project
      - C:\path\to\your\story-project
      - mcp
      - serve
```

## Install the portable analysis skill

The installer extracts the release archive under `%LOCALAPPDATA%\Story\<version>`, including the Hermes package. Copy it into Hermes's plugin directory, then enable it:

```powershell
$version = 'v0.2.0-rc.1'
$hermesHome = if ($env:HERMES_HOME) { $env:HERMES_HOME } else { Join-Path $env:USERPROFILE '.hermes' }
$pluginsDir = Join-Path $hermesHome 'plugins'
New-Item -ItemType Directory -Path $pluginsDir -Force | Out-Null
$plugin = Join-Path $env:LOCALAPPDATA "Story\$version\integrations\agent\hermes-plugin"
Copy-Item -LiteralPath $plugin -Destination (Join-Path $pluginsDir 'story-analysis') -Recurse
hermes plugins enable story-analysis
```

If `story-analysis` is already installed in that Hermes profile, don't overwrite it; follow your normal plugin update process instead. The plugin's MCP entry uses `story` from `PATH` and a package data project by default. When you used the installer, Hermes's same-name `mcp_servers.story` entry points to the installed binary and selected manuscript project instead. The skill is named `story-analysis:story-analysis`. Story tool calls are marked `untrusted` and require user approval in Hermes.

## Acceptance walkthrough

For a disposable fixture project and the previously recorded one-chapter MCP acceptance run, see the [Hermes walkthrough](hermes.md). Live full-manuscript analysis through an active Hermes session has not yet been recorded as a host acceptance run.
