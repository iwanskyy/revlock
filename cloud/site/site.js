const copied = document.documentElement.lang === "pl" ? "Skopiowane" : "Copied";
for (const b of document.querySelectorAll("[data-copy]")) {
  const was = b.textContent;
  b.onclick = async () => {
    await navigator.clipboard.writeText(b.dataset.copy || b.previousElementSibling.textContent.trim());
    b.textContent = copied;
    setTimeout(() => (b.textContent = was), 1600);
  };
}
