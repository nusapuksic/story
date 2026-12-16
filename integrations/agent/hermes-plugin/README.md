# Story analysis for Hermes

This portable Agent Plugins package bundles the Story analysis skill and a local stdio MCP definition. In this repository it is distributed inside the Story release archive at `integrations/agent/hermes-plugin`.

For the guided Windows installation, including binary checksum verification and MCP setup, see [`../SETUP.md`](../SETUP.md). For a disposable project and the recorded one-chapter acceptance run, see [`../hermes.md`](../hermes.md).

To install the package from an extracted release archive, copy this directory to `$HERMES_HOME/plugins/story-analysis` (or `~/.hermes/plugins/story-analysis` when `HERMES_HOME` is unset), then run:

```text
hermes plugins enable story-analysis
```

The skill is namespaced as `story-analysis:story-analysis`. The package MCP definition uses the `story` executable on `PATH` and `${PLUGIN_DATA}/project`. A same-name `mcp_servers.story` entry in Hermes config takes precedence; use it to point at a specific Story binary and manuscript project. Keep the package's `untrusted` setting so Hermes asks before every Story tool call.
