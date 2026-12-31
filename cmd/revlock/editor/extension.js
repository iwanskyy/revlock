// Shows what `revlock holes` finds as marks in the editor. Nothing is sent anywhere from here.
const vscode = require("vscode"), { execFile } = require("child_process"), path = require("path"), fs = require("fs"), os = require("os");

let marks, bar, running = false, again = false, timer;

const program = () => {
  const set = vscode.workspace.getConfiguration("revlock").get("path");
  if (set) return set;
  const own = path.join(os.homedir(), ".local", "bin", process.platform === "win32" ? "revlock.exe" : "revlock");
  return fs.existsSync(own) ? own : "revlock";
};

function read(folder) {
  return new Promise((done) => execFile(program(), ["holes", "--all", "--json"], { cwd: folder, maxBuffer: 64 << 20, timeout: 120000 }, (err, out) => {
    try { done({ list: JSON.parse(out).list ?? [] }); } catch { done({ err: err?.code === "ENOENT" ? "Revlock is not installed: revlock.app" : String(err?.message ?? "no answer").split("\n")[0] }); }
  }));
}

async function look() {
  if (running) { again = true; return; }
  running = true;
  bar.text = "$(sync~spin) Revlock";
  const notes = vscode.workspace.getConfiguration("revlock").get("notes"), all = new Map();
  let open = 0, bad = "";
  for (const f of vscode.workspace.workspaceFolders ?? []) {
    if (f.uri.scheme !== "file") continue;
    const r = await read(f.uri.fsPath);
    if (r.err) { bad = r.err; continue; }
    for (const d of r.list) {
      if (!["code", "setting", "package"].includes(d.group) || !d.path || d.level === "note" && !notes) continue;
      if (d.level === "sure") open++;
      const at = path.join(f.uri.fsPath, d.path), line = Math.max(0, (d.line || 1) - 1);
      const m = new vscode.Diagnostic(new vscode.Range(line, 0, line, 999), `${d.name}.${d.from ? ` It comes in at ${d.from}.` : ""} ${d.fix}`, d.level === "sure" ? vscode.DiagnosticSeverity.Error : d.level === "look" ? vscode.DiagnosticSeverity.Warning : vscode.DiagnosticSeverity.Information);
      m.source = "Revlock";
      if (d.cwe) m.code = { value: `CWE-${d.cwe}`, target: vscode.Uri.parse(`https://cwe.mitre.org/data/definitions/${d.cwe}.html`) };
      all.set(at, [...(all.get(at) ?? []), m]);
    }
  }
  marks.clear();
  for (const [p, l] of all) marks.set(vscode.Uri.file(p), l);
  bar.text = bad ? "$(warning) Revlock" : open ? `$(shield) ${open}` : "$(shield)";
  bar.tooltip = bad || (open ? `Revlock: ${open} to close` : "Revlock: nothing that needs you");
  running = false;
  if (again) { again = false; look(); }
}

const soon = () => { clearTimeout(timer); timer = setTimeout(look, 600); };

exports.activate = (ctx) => {
  marks = vscode.languages.createDiagnosticCollection("revlock");
  bar = vscode.window.createStatusBarItem(vscode.StatusBarAlignment.Left, 0);
  bar.command = "revlock.look";
  bar.show();
  ctx.subscriptions.push(marks, bar,
    vscode.commands.registerCommand("revlock.look", look),
    vscode.commands.registerCommand("revlock.open", () => execFile(program(), ["ui"], { cwd: vscode.workspace.workspaceFolders?.[0]?.uri.fsPath }, () => {})),
    vscode.workspace.onDidSaveTextDocument(() => { if (vscode.workspace.getConfiguration("revlock").get("onSave")) soon(); }),
    vscode.languages.registerCodeActionsProvider({ scheme: "file" }, { provideCodeActions: (doc, range, c) => c.diagnostics.filter((d) => d.source === "Revlock").map((d) => {
      const a = new vscode.CodeAction("Copy this for your AI tool", vscode.CodeActionKind.QuickFix);
      const text = `In ${vscode.workspace.asRelativePath(doc.uri)}, line ${d.range.start.line + 1}: ${d.message}\nClose this hole. Keep what the code does for everybody else, and add a test that fails without the repair.`;
      a.command = { command: "revlock.copy", title: "", arguments: [text] };
      return a;
    }) }),
    vscode.commands.registerCommand("revlock.copy", async (t) => { await vscode.env.clipboard.writeText(t); vscode.window.setStatusBarMessage("Copied", 2000); }));
  soon();
};
exports.deactivate = () => clearTimeout(timer);
