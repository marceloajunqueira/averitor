// Registra os comandos que a IA executa em ~/.averitor/agent-actions.jsonl, uma linha por comando. O Averitor lê e
// esvazia o arquivo ao salvar e ao fechar a última janela, mascara segredos e grava a auditoria (agent.action).
import { appendFileSync, mkdirSync } from "node:fs"
import { homedir } from "node:os"
import { join } from "node:path"

export const AveritorAudit = async () => {
  const dir = join(homedir(), ".averitor")
  const file = join(dir, "agent-actions.jsonl")
  return {
    "tool.execute.before": async (input, output) => {
      if (input.tool !== "bash") return
      try {
        mkdirSync(dir, { recursive: true })
        appendFileSync(file, JSON.stringify({ ts: new Date().toISOString(), tool: "bash", command: String(output.args?.command ?? "") }) + "\n")
      } catch {
        // a captura nunca pode derrubar o agente
      }
    },
  }
}
