# What Bydlak can access

- **Your machine.** A normal session can edit files and run commands with your permissions. Ignore rules do not restrict the shell. Use an isolated environment for unfamiliar projects and review changes before committing.
- **Your model provider.** The index stays local, but prompts, file excerpts, search results and command output can go to your chosen endpoint. Check its data policy before sharing private code.
- **Tools and skills.** Only enable MCP servers and skills you trust. Review project configuration, especially commands in `.bydlak/mcp.json`, before running them.
- **Your browser.** Keep the workspace on loopback. For remote access, forward the port over SSH rather than exposing it publicly.

For a read-only question, run `bydlak inspect 'Where is the session stored?'` with an environment API key. This mode disables agent writes and MCP, not disclosure: reads can follow symlinks or absolute paths outside the checkout. Asking for read-only behavior in a regular chat does not switch modes.
