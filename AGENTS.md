# Agent Notes

- In this Windows workspace, sandboxed shell spawns can fail before commands run with `helper_unknown_error: apply deny-read ACLs`. Start repository shell commands through `C:\Program Files\PowerShell\7\pwsh.exe` with `sandbox_permissions=require_escalated` instead of trying a sandboxed first spawn.

