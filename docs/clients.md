# Connecting an MCP client

sismo is an MCP server. Over HTTP it serves MCP at `/mcp` behind a bearer token (`MCP_TOKEN` or
`MCP_TOKEN_FILE`); over stdio a client starts the binary itself. Every tool but `world_watch` only
reads: give the client free reads, and ask before `world_watch`, which adds and removes watches.

Over HTTP the server is stateless: a client hears its notifications only over stdio, so over HTTP
it reads `world://rising` (or `world://watch/{name}`) again every few minutes instead; a read of
SQLite, no model.

## Claude Code

```sh
claude mcp add --transport http sismo http://localhost:8080/mcp \
  --header "Authorization: Bearer <the token>"
```

Over stdio, with a local binary (it fetches and embeds by itself, so it needs the model too):

```sh
claude mcp add sismo -e SISMO_EMBED_URL=http://localhost:11434 \
  -e SISMO_EMBED_MODEL=paraphrase-multilingual -- /path/to/sismo
```

## Claude Desktop

Claude Desktop starts its local servers over stdio. To reach a sismo running elsewhere over HTTP,
bridge it with `mcp-remote` in `claude_desktop_config.json`:

```json
{
  "mcpServers": {
    "sismo": {
      "command": "npx",
      "args": ["-y", "mcp-remote", "http://sismo.example.org:8080/mcp",
               "--allow-http", "--header", "Authorization:${SISMO_AUTH}"],
      "env": { "SISMO_AUTH": "Bearer <the token>" }
    }
  }
}
```

The header has no space after `Authorization:` and the token sits in `env`: some platforms split
arguments with spaces. `--allow-http` is for a plain-HTTP address on your LAN; drop it behind
HTTPS. Or run sismo itself over stdio there, as for Claude Code: `"command": "/path/to/sismo"` with
`SISMO_EMBED_URL` and `SISMO_EMBED_MODEL` in `env`.

## Any other client

- **Streamable HTTP**: URL `http://<host>:8080/mcp`, header `Authorization: Bearer <token>`.
- **stdio**: command `/path/to/sismo`, with the variables of the README's Configuration (one
  sismo per database: do not point a second one at the database a server already uses).

A good first question for the client: "What is happening in the world today?" It calls
`world_events`, then `world_event` on the stories it picks.

## Eriphe

[Eriphe](eriphe.md) uses sismo as one tool of its catalog, with monitors on `world://rising` and
on each project's `world://watch/{name}`, and skills (in French) built on it: the world this
morning, what touches your projects, project ideas. Its skills are examples to adapt to any
assistant that runs scheduled prompts: [eriphe/skills/](eriphe/skills/).
