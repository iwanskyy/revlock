const f = document.querySelector(".report"), out = f.querySelector("output"), b = f.querySelector("button"), pl = document.documentElement.lang === "pl";
f.onsubmit = async (e) => {
  e.preventDefault();
  if (b.disabled) return;
  b.disabled = true; out.textContent = "";
  const text = (f.dataset.about ? `[${f.dataset.about}] ` : "") + f.text.value;
  const r = await fetch("/api/v1/report", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ text, reply_to: f.reply_to.value }) }).catch(() => null), d = await r?.json().catch(() => null);
  b.disabled = false;
  out.textContent = r?.ok ? (pl ? `Dziękujemy. Numer zgłoszenia: ${d.id}.` : `Thank you. Your report has the number ${d.id}.`) : (!pl && d?.error) || (pl ? "Nie udało się. Spróbuj za minutę." : "That did not work. Try again in a minute.");
  out.className = "small " + (r?.ok ? "good" : "wrong");
  if (r?.ok) f.reset();
};
