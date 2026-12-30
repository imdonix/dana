import { marked } from "marked";
import "./style.css";

interface DocEntry {
  id: string;
  title: string;
  kicker: string;
  raw: string;
}

const DOCS: DocEntry[] = [
  { id: "start", title: "Start here", kicker: "Overview", raw: "/llms.txt" },
  { id: "admin-api", title: "Admin API", kicker: "Configure", raw: "/docs/admin-api.md" },
  { id: "schemas", title: "Schemas", kicker: "Configure", raw: "/docs/schemas.md" },
  { id: "ingestion", title: "Ingestion", kicker: "Collect", raw: "/docs/ingestion.md" },
  { id: "dashboard", title: "Dashboard authoring", kicker: "Visualize", raw: "/docs/dashboard.md" },
  { id: "querying", title: "Querying", kicker: "Visualize", raw: "/docs/querying.md" },
  { id: "game-example", title: "Game walkthrough", kicker: "Example", raw: "/docs/examples/game.md" },
  { id: "development", title: "Development & operations", kicker: "Build", raw: "/docs/development.md" },
];

const app = document.querySelector<HTMLDivElement>("#app");
if (!app) throw new Error("missing #app root");

app.innerHTML = `
  <div class="shell">
    <aside class="sidebar">
      <a class="brand" href="#start" aria-label="dana documentation home">
        <span class="brand-mark">d</span>
        <span>
          <strong>dana</strong>
          <small>donix analytics</small>
        </span>
      </a>
      <nav class="nav" aria-label="Documentation">
        ${["Overview", "Configure", "Collect", "Visualize", "Example", "Build"]
          .map((section) => {
            const entries = DOCS.filter((doc) => doc.kicker === section);
            if (entries.length === 0) return "";
            return `<div class="nav-section">
              <span class="nav-label">${section}</span>
              ${entries
                .map(
                  (doc) =>
                    `<a class="nav-link" data-doc="${doc.id}" href="#${doc.id}">${doc.title}</a>`,
                )
                .join("")}
            </div>`;
          })
          .join("")}
      </nav>
      <div class="sidebar-footer">
        <a href="/llms.txt" target="_blank" rel="noopener">/llms.txt</a>
        <a href="/docs/examples/dashboard.html" target="_blank" rel="noopener">Starter dashboard HTML</a>
        <span class="mono">v1 API</span>
      </div>
    </aside>
    <main class="main">
      <header class="topbar">
        <div>
          <span class="eyebrow" id="doc-kicker"></span>
          <h1 id="doc-title">Loading…</h1>
        </div>
        <div class="actions">
          <a id="raw-link" class="button" target="_blank" rel="noopener">Raw Markdown</a>
          <a class="button button-ghost" href="/llms.txt" target="_blank" rel="noopener">Agent index</a>
        </div>
      </header>
      <article id="content" class="prose" aria-live="polite">
        <p class="muted">Loading documentation…</p>
      </article>
    </main>
  </div>
`;

const contentEl = document.querySelector<HTMLElement>("#content")!;
const titleEl = document.querySelector<HTMLElement>("#doc-title")!;
const kickerEl = document.querySelector<HTMLElement>("#doc-kicker")!;
const rawLink = document.querySelector<HTMLAnchorElement>("#raw-link")!;
const navLinks = Array.from(document.querySelectorAll<HTMLAnchorElement>(".nav-link"));

function currentDoc(): DocEntry {
  const id = window.location.hash.replace(/^#/, "");
  return DOCS.find((doc) => doc.id === id) ?? DOCS[0];
}

let loadSequence = 0;

async function load(doc: DocEntry): Promise<void> {
  const sequence = ++loadSequence;
  titleEl.textContent = doc.title;
  kickerEl.textContent = doc.kicker;
  rawLink.href = doc.raw;
  rawLink.textContent = doc.raw.endsWith(".txt") ? "Raw text" : "Raw Markdown";
  document.title = `${doc.title} · dana docs`;
  navLinks.forEach((link) => {
    const active = link.dataset.doc === doc.id;
    link.classList.toggle("active", active);
    if (active) link.setAttribute("aria-current", "page");
    else link.removeAttribute("aria-current");
  });
  contentEl.innerHTML = `<p class="muted">Loading documentation…</p>`;

  try {
    const response = await fetch(doc.raw, { cache: "no-store" });
    if (!response.ok) throw new Error(`HTTP ${response.status}`);
    const markdown = await response.text();
    const rendered = await marked.parse(markdown, { gfm: true });
    if (sequence !== loadSequence) return;
    contentEl.innerHTML = rendered;
    window.scrollTo({ top: 0, behavior: "instant" as ScrollBehavior });
  } catch (err) {
    if (sequence !== loadSequence) return;
    const message = err instanceof Error ? err.message : String(err);
    contentEl.innerHTML = `<div class="error"><strong>Could not load ${doc.raw}</strong><p>${message}. Raw Markdown is embedded by the dana server; try the raw link above.</p></div>`;
  }
}

window.addEventListener("hashchange", () => void load(currentDoc()));
void load(currentDoc());
