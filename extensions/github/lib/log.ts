// The extension's log: one JSON object a line on standard output, which the journal keeps (systemd adds the time and
// the unit), every line redacted first.
import type { Redactor } from "./redact.ts";

export type LogEvent = Record<string, unknown>;
export type Log = (event: LogEvent) => void;

export function jsonLog(redactor: Redactor, write: (line: string) => void = (line) => void process.stdout.write(line)): Log {
  return (event) => {
    let text: string;
    try {
      text = JSON.stringify(event);
    } catch {
      text = JSON.stringify({ level: event.level ?? "info", msg: String(event.msg ?? ""), error: "the event does not serialise" });
    }
    write(`${redactor.redact(text)}\n`);
  };
}
