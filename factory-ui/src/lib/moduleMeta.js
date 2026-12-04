// Nur Darstellung je Modul-ID. Welche Module es gibt, kommt aus /api/catalog.
// label = verständlicher Name, desc = ein Satz für Nicht-Techniker,
// extension = eigene, hervorgehobene Karte („Erweiterung“).
import {
  Blocks,
  Bot,
  FileText,
  Image as ImageIcon,
  LayoutDashboard,
  Package,
  Palette,
  Search,
  ShoppingCart,
  Users,
} from "lucide-react";

const META = {
  dashboard: {
    icon: LayoutDashboard,
    label: "Dashboard",
    desc: "Besucher ohne Cookies",
    features: ["Besucher-Stats", "Status", "Zu erledigen"],
  },
  content: {
    icon: FileText,
    label: "Inhalte",
    desc: "Seiten mit Block-Editor",
    features: ["Block-Editor", "Versionen", "Pflichtseiten"],
  },
  media: {
    icon: ImageIcon,
    label: "Medien",
    desc: "Bilder hochladen, werden automatisch passend verkleinert.",
    features: ["WebP", "Ordner", "Alt-Texte"],
  },
  seo: {
    icon: Search,
    label: "SEO & GEO",
    desc: "Google, Search Console, KI-Antworten. Google Analytics optional.",
    features: ["Sitemap", "301", "JSON-LD"],
  },
  users: {
    icon: Users,
    label: "Benutzer",
    desc: "Mehrere Personen mit Rollen und Zwei-Faktor-Anmeldung.",
    features: ["Rollen", "2FA", "Protokoll"],
  },
  design: {
    icon: Palette,
    label: "Design",
    desc: "Farben, Schriften und Logo – ohne Code.",
    features: ["Farben", "Schriften", "Logo"],
  },
  themes: {
    icon: Package,
    label: "Themes",
    desc: "Fertige Designs als ZIP hochladen.",
    features: ["ZIP-Upload", "Prüfung", "1-Klick"],
  },
  shop: {
    icon: ShoppingCart,
    label: "Shop",
    desc: "Produkte, Kasse, Rechnungen, Widerrufsbutton.",
    features: ["Produkte", "Kasse", "Rechnungen", "Widerruf"],
  },
  ai: {
    icon: Bot,
    label: "KI-Assistent",
    desc: "Seiten, SEO-Texte und Alt-Texte mit Claude bearbeiten – per Connector, nur als Entwurf. Ohne Häkchen ist im CMS kein KI-Code enthalten.",
    features: [],
    extension: true,
  },
};

const FALLBACK = { icon: Blocks, desc: "Zusatzmodul des STYRIXA CMS.", features: [] };

/** Darstellung für eine Modul-ID; unbekannte IDs bekommen einen neutralen Eintrag. */
export function moduleMeta(id) {
  return Object.hasOwn(META, id) ? META[id] : FALLBACK;
}

/** Anzeigename: Text aus META, sonst der Name aus dem Katalog. */
export function moduleLabel(mod) {
  return moduleMeta(mod.id).label ?? mod.name;
}

const TARGET_META = {
  "linux/amd64": { label: "Linux", sub: "x86_64 · Server/VPS", option: "Linux · Intel/AMD (die meisten Server)" },
  "linux/arm64": { label: "Linux ARM", sub: "arm64 · Graviton/Pi", option: "Linux · ARM" },
  "darwin/arm64": { label: "macOS", sub: "Apple Silicon", option: "macOS · Apple Silicon" },
  "darwin/amd64": { label: "macOS Intel", sub: "x86_64", option: "macOS · Intel" },
  "windows/amd64": { label: "Windows", sub: "x86_64 · .exe", option: "Windows" },
};

/** Darstellung für eine Plattform „goos/goarch“ mit Fallback. */
export function targetMeta(target) {
  if (Object.hasOwn(TARGET_META, target)) return TARGET_META[target];
  const [goos = target, goarch = ""] = target.split("/");
  return { label: goos, sub: goarch, option: goarch ? `${goos} · ${goarch}` : goos };
}

/** Bytes → „12,3 MB“ (de-AT). */
export function formatSize(bytes) {
  const units = ["B", "KB", "MB", "GB"];
  let v = bytes;
  let u = 0;
  while (v >= 1024 && u < units.length - 1) {
    v /= 1024;
    u++;
  }
  return `${v.toLocaleString("de-AT", { maximumFractionDigits: u ? 1 : 0 })} ${units[u]}`;
}
