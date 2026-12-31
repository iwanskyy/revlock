const list = document.querySelector("ul"), form = document.querySelector("form");
const show = (note) => { const li = document.createElement("li"); li.textContent = note.text; list.append(li); };

for (const note of await (await fetch("/api/notes")).json()) show(note);
form.addEventListener("submit", async (event) => {
  event.preventDefault();
  const r = await fetch("/api/notes", { method: "POST", body: JSON.stringify({ text: form.text.value }) });
  if (r.ok) { show(await r.json()); form.reset(); }
});
