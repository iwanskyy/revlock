// What a failure means in plain words, and what to do about it. The lines the program printed stay below, for whoever
// wants them. Only what is certain from the text is explained; for the rest an AI can read the project.
import { h, rp, act, copy, attempt, jump, toast, demo } from "./app.js";
import { openAsk } from "./screens.js";

/** [what to look for, what it means, what helps]. The first that fits wins, so the exact ones come before the general. */
const known = [
  [/Cannot connect to the Docker daemon|docker(?:\.sock)?.*(?:no such file|not running|connection refused)|podman.*(?:cannot connect|refused)/i, "The program that runs the checks is not on.", "Start Docker, Colima or Podman on your computer, then run the check again. Nothing is wrong with your code."],
  [/no space left on device|ENOSPC/i, "The disk is full.", "Make room on your computer. Old containers often take a lot of it. Then run the check again."],
  [/heap out of memory|out of memory|OOMKilled|exit code 137|signal: killed/i, "It ran out of memory.", "Give Docker or Colima more memory in its settings, or let the check do less at once."],
  [/timed? ?out after|context deadline exceeded|exceeded timeout|Test timeout/i, "It took too long and was stopped.", "Something waits for an answer that never comes, or it is only slow. See which test ran last below."],
  [/EADDRINUSE|address already in use/i, "Another program already uses the same port.", "Two things want the same door. Close the other one, or let the program choose a free port."],
  [/ECONNREFUSED|connection refused/i, "It could not reach a program it needs, for example a database.", "The check runs alone in a clean container, so nothing else is running there. Let the test start what it needs, or replace it for the test."],
  [/ENOTFOUND|getaddrinfo|could not resolve host|Temporary failure in name resolution|network is unreachable/i, "It could not reach an address on the internet.", "Checks may download packages and nothing else. If it needs this address, allow it in revlock.toml. Otherwise check your connection and try again."],
  [/npm (?:ERR!|error).*(?:package-lock|lock file)|lockfile.*(?:not up to date|out of date|frozen)|npm ci.*can only install/is, "The list of packages and the lock file do not match.", "Run the install once on your computer, for example npm install, and save the changed lock file."],
  [/ERESOLVE|conflicting peer dependency|version solving failed|dependency conflict/i, "Two packages want different versions of the same thing.", "Update the older of the two, or go back to the version that worked."],
  [/(?:E404|404 Not Found).*(?:npm|registry)|No matching distribution found|npm (?:ERR!|error) 404/is, "A package with this name or version does not exist.", "Look for a typing mistake in its name. AI tools sometimes make package names up, so do not install a similar one without looking at it."],
  [/Cannot find module ['"]?(\.[^'"\n]*)|Module not found.*['"](\.[^'"\n]*)/i, "A file is asked for that is not there.", "It was moved, renamed, or never saved. Correct the path where it is used, or add the file."],
  [/Cannot find module|Module not found|ModuleNotFoundError|No module named|no required module provides|unresolved import/i, "A package is used that is not installed.", "Add it to the project's list of packages. It may be on your computer already, but the check starts clean."],
  [/command not found|not found in \$PATH|executable file not found|: not found$/im, "The check calls a program that is not in its container.", "Install it in an earlier step, or choose a container in revlock.toml that has it."],
  [/^(?:A password or key is|\d+ passwords or keys are) in the code/, "A password or key is written in the code.", "Make a new one at the service it belongs to, then take it out of the file. Under Safety, Leaks shows every place."],
  [/(?:Missing|undefined|not set|required).{0,40}(?:env|environment variable|API[_ ]?KEY|SECRET|TOKEN)|KeyError: ['"][A-Z_]{4,}/i, "A setting or key is missing.", "The check does not see the secrets on your computer, on purpose. Let the test use a made-up value."],
  [/EACCES|permission denied/i, "It was not allowed to touch a file.", "Often a script is not marked as a program, or something writes outside the project folder."],
  [/<<<<<<<|merge conflict/i, "Two versions of the same lines are still side by side in a file.", "Look for the marks <<<<<<< and >>>>>>>, keep what is right and remove the marks."],
  [/error TS\d+|is not assignable to|Property '.*' does not exist on type/i, "A value has a different shape than the code expects.", "The line below says which one. It would have broken while somebody uses it, so this is found early."],
  [/SyntaxError|unexpected token|syntax error|IndentationError|expected ['"]?[;)}]/i, "The code has a typing mistake, so it cannot be read at all.", "Look at the file and line below. Often a bracket, a quote or a comma is missing."],
  [/ReferenceError|is not defined|undefined: |undeclared name|NameError|cannot find name/i, "A name is used that does not exist.", "It is spelled differently somewhere, or something was not brought in at the top of the file."],
  [/Cannot read propert(?:y|ies) of (?:undefined|null)|NoneType.*has no attribute|nil pointer dereference|NullPointerException/i, "The code uses something that is not there yet.", "A value is empty at this moment. Handle the empty case, or find out why it did not arrive."],
  [/UnhandledPromiseRejection|uncaught exception|panic: /i, "The program broke off in the middle.", "Something went wrong that the code did not expect. The first line below that names your own file is where to look."],
  [/snapshot.{0,30}(?:does not match|obsolete|mismatch|failed)/i, "The result looks different than the saved one.", "If the change was on purpose, save the new version. If not, something changed that should not have."],
  [/AssertionError|assert|expected.{0,200}(?:received|got|actual|but)|not ok \d+|--- FAIL|FAILED|✕|✗|test(?:s)? failed/is, "A test expected something else.", "The code runs, but gives a different result than the test says. Either the change broke it, or the test describes the old way."],
  [/eslint|prettier|\blint\b|gofmt|ruff|formatting/i, "The code works, but does not follow the project's writing rules.", "Most of these can be corrected automatically. Let your AI tool or the project's format command do it."],
];
export function meaning(text) {
  for (const [re, what, todo] of known) if (re.test(text)) return { what, todo };
  return null;
}

/** The first place in the project that the message names. */
export const place = (text) => /(?:^|[\s(/"'])((?!node_modules|usr\/|go\/pkg)(?:[\w@.-]+\/)*[\w@-]+\.(?:m?[jt]sx?|py|go|rs|rb|php|java|kt|swift|css|html|vue|svelte|c|cc|cpp|h|cs|toml|json|ya?ml))[:(](\d+)/m.exec(text.replace(/(?:file:\/\/)?\/(?:src|work|app|repo|workspace)\//g, " "));

/** The box above a failure: what it means, what helps, and an AI for the rest. */
export function why(text, step) {
  if (!text) return null;
  const m = meaning(text), at = place(text), t = text.split("\n").slice(0, 30).join("\n");
  const ask = act("Let an AI explain it", async () => {
    await rp("/answers", { question: `The check “${step || "check"}” failed. Explain in simple words what went wrong, why, and the smallest change that corrects it. This is what it printed:\n\n${t.slice(0, 700)}` });
    toast("It reads the project. This takes a minute or two.");
    await openAsk();
  });
  const task = act("Make a task of it", async () => {
    const i = await rp("/issues", { title: m ? m.what.replace(/\.$/, "") + (at ? ` (${at[1]})` : "") : `The check ${step || ""} fails`.replace("  ", " "), body: `${m ? m.what + " " + m.todo + "\n\n" : ""}${t}`, priority: "high" });
    toast("Written down");
    await jump("issues", i.id);
  });
  return h("section.why", h("p.big", m ? m.what : "This failure is not one Revlock can explain by itself."), m && h("p", m.todo), at && h("p.dim", "Look here first: ", h("button.txt.mono", { onclick: () => attempt(() => copy(`${at[1]}:${at[2]}`)) }, `${at[1]}:${at[2]}`)),
    !demo && h("div.acts", ask, task));
}
