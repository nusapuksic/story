# Story analysis for Hermes

This portable Agent Plugins package bundles the Story analysis skill and a local stdio MCP
configuration. Install a Story release binary and make `story` available on the executable search
path before enabling the package.

The packaged MCP server binds to `${PLUGIN_DATA}/project`. Prepare that project with the Story
CLI, or add a same-name `mcp_servers.story` entry to Hermes `config.yaml` with an explicit Story
binary and project path. Hermes gives a same-name native server entry precedence over the package
entry, which is useful when working with an existing project. Keep the project path absolute.

This package asks Hermes to mark the Story server `untrusted`. In the installed Hermes version,
every Story tool call requires user approval, including calls annotated read-only. Other hosts
ignore this Hermes-specific trust setting and must apply their own approval policy.

Publish the package in a Git repository, then install it using
`hermes plugins install owner/repository --no-enable`, inspect it with
`hermes plugins list`, then enable it with `hermes plugins enable story-analysis`. The package
skill is namespaced by Hermes as `story-analysis:story-analysis`.

For a complete disposable-project walkthrough and verified host version, see
[`../hermes.md`](../hermes.md).
