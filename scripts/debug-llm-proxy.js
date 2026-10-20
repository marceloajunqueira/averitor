#!/usr/bin/env node
// Proxy de diagnóstico: fica entre o OpenCode e o provedor de IA e registra cada requisição (hora, rota, tamanho do corpo,
// modelo, max_tokens, status, tempo e cabeçalhos de limite/Retry-After). Não grava chaves nem o conteúdo das mensagens.
// Uso: UPSTREAM=https://<recurso>.services.ai.azure.com/openai/v1 node scripts/debug-llm-proxy.js [porta]
// Depois aponte o baseURL do provedor para http://127.0.0.1:<porta> e leia o resumo no log (padrão: ./llm-proxy.log).
'use strict';
const http = require('http');
const https = require('https');
const fs = require('fs');

const upstream = process.env.UPSTREAM;
if (!upstream) {
  console.error('Defina UPSTREAM com o baseURL real do provedor.');
  process.exit(1);
}
const base = new URL(upstream.replace(/\/+$/, ''));
const port = Number(process.argv[2] || process.env.PORT || 18080);
const logFile = process.env.LOG_FILE || 'llm-proxy.log';
const started = Date.now();
let seq = 0;
let inflight = 0; // requisições em andamento neste momento

const RATE_HEADERS = /^(retry-after|retry-after-ms|x-ratelimit|x-rate|ratelimit|azure-openai|x-ms-region|apim|x-request-id|x-ms-)/i;

function log(rec) {
  fs.appendFileSync(logFile, JSON.stringify({ t: new Date().toISOString(), ...rec }) + '\n');
}

http.createServer((req, res) => {
  const id = ++seq;
  const t0 = Date.now();
  const concurrent = ++inflight;
  const chunks = [];
  req.on('data', (c) => chunks.push(c));
  req.on('end', () => {
    const body = Buffer.concat(chunks);
    let meta = {};
    try {
      const j = JSON.parse(body.toString('utf8'));
      meta = {
        model: j.model,
        stream: j.stream,
        max_tokens: j.max_tokens ?? j.max_completion_tokens ?? j.max_output_tokens,
        messages: Array.isArray(j.messages) ? j.messages.length : undefined,
        tools: Array.isArray(j.tools) ? j.tools.length : undefined,
        cache_control: /cache_control/.test(body.toString('utf8')),
      };
    } catch (_) { /* corpo que não é JSON */ }

    const path = base.pathname.replace(/\/$/, '') + req.url;
    const headers = { ...req.headers, host: base.host, 'content-length': body.length };
    const lib = base.protocol === 'https:' ? https : http;
    const up = lib.request({ hostname: base.hostname, port: base.port || undefined, path, method: req.method, headers }, (ur) => {
      const rate = {};
      for (const [k, v] of Object.entries(ur.headers)) if (RATE_HEADERS.test(k)) rate[k] = v;
      let errBody = '';
      ur.on('data', (c) => { if (ur.statusCode >= 400 && errBody.length < 600) errBody += c.toString('utf8'); });
      ur.on('end', () => {
        inflight--;
        log({ id, method: req.method, path: req.url, bytes: body.length, ...meta, status: ur.statusCode, ms: Date.now() - t0,
          concurrent, sinceStartS: Math.round((Date.now() - started) / 1000), rate, error: errBody || undefined });
      });
      res.writeHead(ur.statusCode, ur.headers);
      ur.pipe(res);
    });
    up.on('error', (e) => {
      inflight--;
      log({ id, path: req.url, bytes: body.length, ...meta, status: 'erro-de-rede', error: String(e.message), ms: Date.now() - t0 });
      res.writeHead(502);
      res.end();
    });
    up.end(body);
  });
}).listen(port, '127.0.0.1', () => console.error(`proxy de diagnóstico em http://127.0.0.1:${port} -> ${base.origin}${base.pathname} (log: ${logFile})`));
