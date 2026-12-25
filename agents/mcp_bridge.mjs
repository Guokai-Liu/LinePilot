#!/usr/bin/env node
// One-shot official MCP client. Python nodes call this via stdin; the stdio
// MCP server process is spawned, initialized, called, and closed every time.
import { Client } from '@modelcontextprotocol/sdk/client/index.js'
import { StdioClientTransport } from '@modelcontextprotocol/sdk/client/stdio.js'
import fs from 'fs'
import path from 'path'
import { fileURLToPath } from 'url'
const dir = path.dirname(fileURLToPath(import.meta.url))
let inp = ''
for await (const chunk of process.stdin) inp += chunk
let req
try { req = JSON.parse(inp || '{}') } catch (e) { console.log(JSON.stringify({ ok: false, error: 'invalid bridge input' })); process.exit(0) }
const serverPath = process.env.LINE_PILOT_MCP_SERVER || path.join(dir, 'mcp_server.mjs')
try {
  if (!fs.existsSync(serverPath)) throw new Error('MCP server path missing: ' + serverPath)
  const transport = new StdioClientTransport({ command: process.execPath, args: [serverPath], env: { ...process.env, LINE_PILOT_API_BASE: process.env.LINE_PILOT_API_BASE || 'http://127.0.0.1:8787' } })
  const client = new Client({ name: 'linepilot-langgraph-nodes', version: '5.0.0' })
  await client.connect(transport)
  let payload
  if (req.action === 'list') { payload = await client.listTools() }
  else { payload = await client.callTool({ name: req.name, arguments: req.arguments || {} }) }
  console.log(JSON.stringify({ ok: true, payload }))
  await client.close()
} catch (e) {
  console.log(JSON.stringify({ ok: false, error: String(e && e.message ? e.message : e) }))
}
