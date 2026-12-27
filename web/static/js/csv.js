// Reads a list that was saved as CSV by Google Sheets, Excel or another program.

// decodeCSV turns the bytes of a file into text. Excel also saves in the old
// Windows characters. It gives nothing for a file that is not text.
export function decodeCSV(bytes) {
  if (bytes[0] === 0xff && bytes[1] === 0xfe) return new TextDecoder('utf-16le').decode(bytes);
  if (bytes.includes(0)) return '';
  try {
    return new TextDecoder('utf-8', { fatal: true }).decode(bytes);
  } catch {
    return new TextDecoder('windows-1252').decode(bytes);
  }
}

// parseCSV gives rows of cells. It finds out itself which sign is between the
// cells: the one that is most on the first line, outside quotes.
export function parseCSV(text) {
  text = text.replace(/^\ufeff/, '');
  let line = '';
  let quoted = false;
  for (const c of text) {
    if (c === '"') quoted = !quoted;
    else if (!quoted && (c === '\n' || c === '\r')) break;
    else if (!quoted) line += c;
  }
  const count = (c) => line.split(c).length;
  const sep = [',', ';', '\t'].sort((a, b) => count(b) - count(a))[0];
  const rows = [];
  let row = [];
  let cell = '';
  quoted = false;
  const endCell = () => { row.push(cell.trim()); cell = ''; };
  const endRow = () => { endCell(); if (row.some(Boolean)) rows.push(row); row = []; };
  for (let i = 0; i < text.length; i++) {
    const c = text[i];
    if (quoted) {
      if (c !== '"') cell += c;
      else if (text[i + 1] === '"') { cell += '"'; i++; } else quoted = false;
    } else if (c === '"' && !cell.trim()) { cell = ''; quoted = true; } else if (c === sep) endCell();
    else if (c === '\n') endRow();
    else if (c !== '\r') cell += c;
  }
  endRow();
  return rows;
}

// What the columns are usually called, the surest names first.
const NAMES = {
  name: [/spelersnaam|gamer|nick|bijnaam|pseudo|player|spielername|jugador/i, /naam|\bname|\bnom\b|nombre/i],
  games: [/game|spel|\bjeux?\b|spiel|juego/i],
  days: [/dag|\bdays?\b|jour|\btage?\b|d[ií]as?\b|wanneer|when|quand|wann|cu[aá]ndo/i],
  note: [/allerg|alerg|dieet|diet/i, /opmerking|\bnote|remark|comment|remarque|bemerkung|coment|nota/i],
};

// guessColumns proposes which column holds what; -1 when there is none. A
// column with e-mail addresses is never proposed.
export function guessColumns(rows) {
  const [head, ...rest] = rows;
  const used = new Set(head.map((_, i) => i).filter((i) => rest.some((r) => /\S@\S/.test(r[i] || ''))));
  const out = {};
  for (const [what, list] of Object.entries(NAMES)) {
    out[what] = -1;
    for (const re of list) {
      const i = head.findIndex((x, n) => !used.has(n) && re.test(x));
      if (i >= 0) {
        out[what] = i;
        used.add(i);
        break;
      }
    }
  }
  return out;
}
