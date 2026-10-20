#!/usr/bin/env node
// Resume o log do debug-llm-proxy.js: requisições por minuto, status, maior corpo e cabeçalhos de limite vistos.
'use strict';
const fs = require('fs');
const file = process.argv[2] || 'llm-proxy.log';
const rows = fs.readFileSync(file, 'utf8').split('\n').filter(Boolean).map((l) => JSON.parse(l));
if (!rows.length) { console.log('log vazio'); process.exit(0); }
const byMin = {};
const status = {};
let maxBytes = 0;
let maxInflight = 0;
const titleLike = rows.filter((r) => r.max_tokens && r.max_tokens <= 100).length;
for (const r of rows) {
  const m = r.t.slice(0, 16);
  byMin[m] = (byMin[m] || 0) + 1;
  status[r.status] = (status[r.status] || 0) + 1;
  maxBytes = Math.max(maxBytes, r.bytes || 0);
  maxInflight = Math.max(maxInflight, r.concurrent || 0);
}
console.log('total de requisições:', rows.length);
console.log('por status:', status);
console.log('máx. simultâneas:', maxInflight, '| maior corpo (KB):', Math.round(maxBytes / 1024), '| pedidos com max_tokens<=100 (títulos):', titleLike);
console.log('por minuto:', byMin);
const first429 = rows.find((r) => r.status === 429);
if (first429) console.log('\nprimeiro 429:', JSON.stringify(first429, null, 2));
