// Verificação estática de i18n: nenhum texto de interface pode ficar fora do catálogo (FR-023).
// Uso: node scripts/i18n-lint.mjs  (ou importe lintHardcoded/lintKeys nos testes).
import { readFileSync, readdirSync, statSync } from 'node:fs';
import { join, relative } from 'node:path';

const LETTERS = /[A-Za-zÀ-ÿ]{2,}/;
const TEXT_ATTRS = ['aria-label', 'title', 'alt', 'placeholder', 'label', 'supporting-text'];

function walk(dir, out = []) {
  for (const name of readdirSync(dir)) {
    const p = join(dir, name);
    if (statSync(p).isDirectory()) walk(p, out);
    else if (p.endsWith('.ts')) out.push(p);
  }
  return out;
}

/** Percorre um template literal a partir de i (logo depois da crase de abertura); devolve o texto estático e o fim. */
function readTemplate(src, i) {
  let text = '';
  while (i < src.length) {
    const c = src[i];
    if (c === '\\') {
      text += src.slice(i, i + 2);
      i += 2;
    } else if (c === '`') {
      return { text, end: i + 1 };
    } else if (c === '$' && src[i + 1] === '{') {
      text += '\u0000';
      i = skipExpression(src, i + 2);
    } else {
      text += c;
      i++;
    }
  }
  return { text, end: i };
}

/** Pula uma expressão ${...}, inclusive templates aninhados. */
function skipExpression(src, i) {
  let depth = 1;
  while (i < src.length && depth > 0) {
    const c = src[i];
    if (c === '`') i = readTemplate(src, i + 1).end;
    else if (c === "'" || c === '"') {
      const q = c;
      i++;
      while (i < src.length && src[i] !== q) i += src[i] === '\\' ? 2 : 1;
      i++;
    } else {
      if (c === '{') depth++;
      if (c === '}') depth--;
      i++;
    }
  }
  return i;
}

/** Textos estáticos de todos os templates html`...` do arquivo. */
export function htmlTemplates(src) {
  const out = [];
  const re = /\bhtml`/g;
  let m;
  while ((m = re.exec(src))) {
    const { text, end } = readTemplate(src, m.index + m[0].length);
    out.push({ text, line: src.slice(0, m.index).split('\n').length });
    re.lastIndex = end;
  }
  return out;
}

export function lintHardcoded(srcDir) {
  const problems = [];
  for (const file of walk(srcDir)) {
    const rel = relative(srcDir, file);
    if (rel.startsWith('i18n')) continue;
    const src = readFileSync(file, 'utf8');
    for (const { text, line } of htmlTemplates(src)) {
      for (const m of text.matchAll(/>([^<>\u0000]*)</g)) {
        if (LETTERS.test(m[1])) problems.push(`${rel}:${line}: texto fora do catálogo: "${m[1].trim()}"`);
      }
      for (const attr of TEXT_ATTRS) {
        for (const m of text.matchAll(new RegExp(`\\s${attr}="([^"\\u0000]*)"`, 'g'))) {
          if (LETTERS.test(m[1])) problems.push(`${rel}:${line}: atributo ${attr} fora do catálogo: "${m[1]}"`);
        }
      }
    }
    for (const m of src.matchAll(/this\.(?:error|message)\s*=\s*'([^']*)'/g)) {
      if (LETTERS.test(m[1])) problems.push(`${rel}: mensagem ao usuário fora do catálogo: "${m[1]}"`);
    }
  }
  return problems;
}

/** Chaves usadas em t('chave') que não existem no catálogo. */
export function lintKeys(srcDir, catalog) {
  const missing = [];
  for (const file of walk(srcDir)) {
    const src = readFileSync(file, 'utf8');
    for (const m of src.matchAll(/\bt\(\s*'([a-z0-9_.]+)'/g)) {
      if (!(m[1] in catalog)) missing.push(`${relative(srcDir, file)}: chave ausente no catálogo: ${m[1]}`);
    }
  }
  return missing;
}

if (import.meta.url === `file://${process.argv[1]}`) {
  const src = new URL('../src', import.meta.url).pathname;
  const catalog = JSON.parse(readFileSync(join(src, 'i18n/pt-BR.json'), 'utf8'));
  const problems = [...lintHardcoded(src), ...lintKeys(src, catalog)];
  if (problems.length) {
    console.error(problems.join('\n'));
    process.exit(1);
  }
  console.log('i18n ok');
}
