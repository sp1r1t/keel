// Search over all pages, from search.json (keel docs --json). Every word must match.
(async () => {
  const boxes = document.querySelectorAll("input.search");
  if (!boxes.length) return;
  let topics = null;
  const load = async () => topics ??= await (await fetch("search.json")).json();
  const slug = (s) => s.toLowerCase().replace(/[^\w\s-]/g, "").trim().replace(/\s+/g, "-");
  const esc = (s) => s.replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" })[c]);
  const plain = (s) => s.replace(/[`*_]|\[([^\]]*)\]\([^)]*\)/g, (m, t) => t ?? "");

  for (const box of boxes) {
    const results = box.nextElementSibling;
    box.addEventListener("input", async () => {
      const words = box.value.toLowerCase().split(/\s+/).filter(Boolean);
      if (!words.length) { results.hidden = true; return; }
      const hits = [];
      for (const t of await load()) {
        for (const s of t.sections || []) {
          const text = plain(`${s.heading}\n${s.text}`);
          if (!words.every((w) => (t.title + " " + text).toLowerCase().includes(w))) continue;
          const line = text.split("\n").find((l) => words.some((w) => l.toLowerCase().includes(w))) || "";
          const href = `${t.name}.html${s.heading ? "#" + slug(s.heading) : ""}`;
          hits.push(`<li><a href="${href}">${esc(t.title)}${s.heading ? " › " + esc(s.heading) : ""}` +
            `<small>${esc(line.replace(/^[-\d.\s]+/, "").slice(0, 110))}</small></a></li>`);
        }
      }
      results.innerHTML = hits.slice(0, 25).join("") || "<li><small>Nothing found</small></li>";
      results.hidden = false;
    });
  }
})();
