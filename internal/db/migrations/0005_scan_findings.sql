-- Achados da varredura de segredos: só a regra, o arquivo e a linha; o valor do segredo nunca é gravado.

CREATE TABLE scan_findings (
  id      TEXT PRIMARY KEY,
  scan_id TEXT NOT NULL REFERENCES scan_results(id) ON DELETE CASCADE,
  rule_id TEXT NOT NULL,
  file    TEXT NOT NULL,
  line    INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX scan_findings_scan ON scan_findings(scan_id);
