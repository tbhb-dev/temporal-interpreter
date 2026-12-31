// A stdio MCP server with one read-only tool. The test counts invocations
// independently of model requests, even across server restarts.
import { appendFileSync } from 'node:fs'
import { createInterface } from 'node:readline'

const tool = {
  name: 'receipt',
  description: 'Read the offline test receipt.',
  inputSchema: { type: 'object', properties: {} },
  annotations: { readOnlyHint: true, openWorldHint: false },
}

for await (const line of createInterface({ input: process.stdin })) {
  const { id, method, params } = JSON.parse(line)
  if (id === undefined) continue
  let result
  switch (method) {
    case 'initialize':
      result = {
        protocolVersion: params.protocolVersion,
        capabilities: { tools: {} },
        serverInfo: { name: 'probe', version: '1' },
      }
      break
    case 'tools/list':
      result = { tools: [tool] }
      break
    case 'tools/call':
      if (params.name !== tool.name) break
      appendFileSync(process.argv[2], 'receipt\n')
      result = { content: [{ type: 'text', text: 'RECEIPT_7391' }] }
      break
    case 'ping':
      result = {}
  }
  const reply = result ? { result } : { error: { code: -32601, message: 'unsupported' } }
  console.log(JSON.stringify({ jsonrpc: '2.0', id, ...reply }))
}
