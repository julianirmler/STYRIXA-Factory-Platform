import { useEffect, useMemo, useRef, useState } from "react";
import { AlertTriangle, ArrowLeft, Loader2, RotateCcw } from "lucide-react";
import { AREA_STYLE, areasIn, filterByArea, formatDate, getNews, releaseTitle, versionLabel } from "./lib/news.js";
import { newsHelp } from "./help/neuigkeiten.js";

// „Neuigkeiten“ (Session F.2): CHANGELOG.md als Liste im D.2-Design. Texte
// kommen als Stücke vom Server und werden von React escaped dargestellt.

function Text({ spans }) {
  return spans.map((s, i) =>
    s.code ? (
      <code key={i} className="rounded bg-slate-100 px-1 py-0.5 font-mono text-[0.9em] break-words">
        {s.t}
      </code>
    ) : s.strong ? (
      <strong key={i}>{s.t}</strong>
    ) : (
      <span key={i}>{s.t}</span>
    )
  );
}

function AreaBadge({ area }) {
  return (
    <span className={`mr-2 inline-block rounded-md border px-1.5 py-0.5 align-[1px] text-xs font-semibold ${AREA_STYLE[area] ?? AREA_STYLE.Betrieb}`}>
      {area}
    </span>
  );
}

export default function News() {
  const [data, setData] = useState(null);
  const [error, setError] = useState(false);
  const [tryNo, setTryNo] = useState(0);
  const [area, setArea] = useState("alle");
  const headingRef = useRef(null);

  useEffect(() => {
    const ac = new AbortController();
    setError(false);
    getNews(ac.signal)
      .then(setData)
      .catch((e) => e.name !== "AbortError" && setError(true));
    return () => ac.abort();
  }, [tryNo]);

  useEffect(() => headingRef.current?.focus(), []);

  const releases = useMemo(() => filterByArea(data?.releases ?? [], area), [data, area]);
  const areas = useMemo(() => areasIn(data?.releases ?? []), [data]);

  return (
    <main className="mx-auto flex w-full max-w-[860px] flex-col gap-6 px-4 pt-6 pb-12 md:px-8 md:pt-10">
      <div>
        <a href="#" className="mb-4 inline-flex min-h-11 items-center gap-2 text-[15px] font-medium">
          <ArrowLeft aria-hidden="true" className="h-4 w-4" /> Zurück zur Factory
        </a>
        <h1 ref={headingRef} tabIndex={-1} className="mb-2 font-display text-[28px] leading-tight font-bold tracking-tight outline-none md:text-4xl">
          Neuigkeiten
        </h1>
        <p className="max-w-[640px] text-[17px] leading-relaxed text-slate-600">Was sich an STYRIXA CMS und an der Factory geändert hat.</p>
        {data && (
          <p className="mt-2 text-sm text-slate-600">
            Installierte Factory: <span className="font-semibold text-ink">{versionLabel(data.version)}</span>
          </p>
        )}
      </div>

      <details className="rounded-2xl border border-line bg-white px-4 py-1 text-sm text-slate-700">
        <summary className="flex min-h-11 cursor-pointer items-center font-semibold">{newsHelp.title}</summary>
        <ol className="mt-1 flex list-decimal flex-col gap-2 pl-5 leading-relaxed">
          {newsHelp.steps.map((s) => (
            <li key={s}>{s}</li>
          ))}
        </ol>
        <p className="mt-3 leading-relaxed">{newsHelp.unreleased}</p>
        <p className="mt-2 mb-3 leading-relaxed">{newsHelp.version}</p>
      </details>

      {error ? (
        <div className="flex flex-col items-start gap-3 rounded-2xl border border-line bg-white p-5" role="alert">
          <p className="flex items-center gap-2 font-semibold">
            <AlertTriangle aria-hidden="true" className="h-5 w-5 text-warn" /> Die Neuigkeiten konnten nicht geladen werden.
          </p>
          <button
            type="button"
            onClick={() => setTryNo((n) => n + 1)}
            className="inline-flex min-h-11 items-center justify-center gap-2 rounded-xl border border-slate-300 bg-white px-4 text-[15px] font-medium"
          >
            <RotateCcw aria-hidden="true" className="h-4 w-4" /> Erneut versuchen
          </button>
        </div>
      ) : !data ? (
        <p className="flex items-center gap-2 text-sm text-slate-600" role="status">
          <Loader2 aria-hidden="true" className="h-5 w-5 animate-spin text-accent" /> Lade Neuigkeiten …
        </p>
      ) : (
        <>
          {areas.length > 1 && (
            <div role="group" aria-label="Nach Bereich filtern" className="flex flex-wrap gap-2">
              {["alle", ...areas].map((a) => (
                <button
                  key={a}
                  type="button"
                  aria-pressed={area === a}
                  onClick={() => setArea(a)}
                  className={[
                    "inline-flex min-h-11 items-center rounded-full border px-4 text-[15px] font-medium",
                    area === a ? "border-accent bg-accent text-white" : "border-slate-300 bg-white text-ink hover:border-slate-400",
                  ].join(" ")}
                >
                  {a === "alle" ? "Alle" : a}
                </button>
              ))}
            </div>
          )}
          <p className="sr-only" role="status">
            {releases.length === 0 ? "Keine Einträge" : `${releases.length} Versionen angezeigt`}
          </p>
          {releases.length === 0 && <p className="text-slate-600">Für diesen Bereich gibt es noch keine Einträge.</p>}
          {releases.map((r) => (
            <section
              key={r.version}
              aria-labelledby={`rel-${r.version}`}
              className={`rounded-2xl border bg-white p-5 md:p-6 ${r.unreleased ? "border-dashed border-orange-400" : "border-line"}`}
            >
              <h2 id={`rel-${r.version}`} className="flex flex-wrap items-baseline gap-x-3 gap-y-1 font-display text-xl font-bold">
                {releaseTitle(r)}
                {r.date && <span className="text-sm font-normal text-slate-600">{formatDate(r.date)}</span>}
                {r.unreleased && <span className="text-sm font-normal text-slate-700">läuft im Testsystem, noch nicht veröffentlicht</span>}
              </h2>
              {r.groups.map((g) => (
                <div key={g.name} className="mt-4">
                  <h3 className="mb-2 text-[15px] font-semibold text-slate-700">{g.name}</h3>
                  <ul className="flex flex-col gap-2 leading-relaxed">
                    {g.items.map((it, i) => (
                      <li key={i} className="break-words">
                        <AreaBadge area={it.area} />
                        <Text spans={it.text} />
                        {it.children?.length > 0 && (
                          <ul className="mt-1 list-disc pl-6 text-slate-700">
                            {it.children.map((c, j) => (
                              <li key={j}>
                                <Text spans={c.text} />
                              </li>
                            ))}
                          </ul>
                        )}
                      </li>
                    ))}
                  </ul>
                </div>
              ))}
            </section>
          ))}
        </>
      )}
    </main>
  );
}
