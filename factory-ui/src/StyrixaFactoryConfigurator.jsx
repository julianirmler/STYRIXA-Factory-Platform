import React, { useEffect, useMemo, useReducer, useRef, useState } from "react";
import { AlertTriangle, Check, Clock, Copy, Download, ExternalLink, KeyRound, Loader2, Lock, LogOut, Newspaper, RotateCcw, Shield, X } from "lucide-react";
import { getBuild, getCatalog, selectPackage, startBuild, streamDeploy as apiStreamDeploy } from "./lib/api.js";
import {
  availability,
  AVAILABILITY_TEXT,
  BUILD_POLL_MS,
  buildErrorMessage,
  buildReducer,
  buildSteps,
  initialBuild,
  isBuilding,
} from "./lib/build.js";
import { normalize, toggle as toggleSelection } from "./lib/selection.js";
import { ENV_TEXT } from "./lib/auth.js";
import { NEWS_HASH } from "./lib/news.js";
import News from "./News.jsx";
import { formatSize, moduleLabel, moduleMeta, targetMeta } from "./lib/moduleMeta.js";
import { activePreset, groupModules, presetSelection, PRESETS } from "./lib/presets.js";
import {
  compareFingerprint,
  deployBody,
  deployReducer,
  doneSteps,
  hostKeyCheckCommand,
  initialDeploy,
  pinKey,
  validateDeploy,
} from "./lib/deployFlow.js";
import { authorizedKeysCommand, canGenerate, generateDeployKey, KEY_FILENAME } from "./lib/sshkey.js";
import { deployKeyHelp } from "./help/deployKey.js";

/* ------------------------------------------------------------------ */
/*  STYRIXA Factory – Zusammenstellen → Ausliefern → Installieren      */
/*  Module, Abhängigkeiten und Plattformen kommen aus GET /api/catalog */
/*  (signierte modules.json). Die Factory baut nicht selbst: jede      */
/*  Auswahl wird einem signierten Paket zugeordnet; fehlt es, baut     */
/*  GitHub Actions es bei Bedarf nach (ADR-015, Wartezustand).         */
/*  Gestaltung: docs/design/factory (Session D.2).                     */
/* ------------------------------------------------------------------ */

const STEPS = ["Zusammenstellen", "Ausliefern", "Installieren"];

const DELIVERY = [
  { id: "ssh", label: "Eigener Server", sub: "VPS oder Cloud-Server mit SSH-Zugang, z. B. easyname Cloud Server.", badge: "Empfohlen", summary: "Eigener Server (SSH)" },
  { id: "ftp", label: "Webspace", sub: "Shared Hosting per FTPS. Der Tarif muss eigene Programme (CGI) erlauben – wir prüfen das vorher.", summary: "Webspace (FTPS)" },
  { id: "download", label: "Nur herunterladen", sub: "Du bekommst die signierte Datei und installierst selbst.", summary: "Herunterladen" },
];

const SELECT_DEBOUNCE_MS = 150;
const MAX_KEY_BYTES = 64 * 1024;

/* ------------------------------ Bausteine ------------------------------ */
export const btnPrimary =
  "inline-flex min-h-12 items-center justify-center gap-2 rounded-xl bg-accent px-5 text-base font-semibold text-white no-underline hover:bg-accent-hover hover:text-white disabled:cursor-not-allowed disabled:bg-slate-300 disabled:text-slate-600";
const btnSecondary =
  "inline-flex min-h-11 items-center justify-center gap-2 rounded-xl border border-slate-300 bg-white px-4 text-[15px] font-medium text-ink no-underline hover:border-slate-400 hover:text-ink disabled:cursor-not-allowed disabled:opacity-60";
export const inputCls =
  "min-h-11 w-full rounded-[10px] border border-slate-300 bg-white px-3 py-2.5 text-base font-normal text-ink disabled:bg-slate-100";
export const card = "rounded-2xl border border-line bg-white";
export const h1Cls = "mb-2 font-display text-[28px] leading-tight font-bold tracking-tight outline-none md:text-4xl";
export const leadCls = "max-w-[640px] text-[17px] leading-relaxed text-slate-600";
const h2Small = "mb-3 text-[15px] font-semibold text-slate-700";

const CheckIcon = ({ className = "h-4 w-4" }) => <Check aria-hidden="true" className={className} strokeWidth={2.5} />;

/* --------------------------- Hauptkomponente --------------------------- */
// env: Betriebsart der factory-api (local/test/prod); onLogout nur online.
export default function StyrixaFactoryConfigurator({ env = "local", onLogout }) {
  // Katalog
  const [catalog, setCatalog] = useState(null); // {release, modules, targets}
  const [catalogError, setCatalogError] = useState(null);
  const [catalogTry, setCatalogTry] = useState(0);

  const [step, setStep] = useState(1);

  // Hash-Ansicht (#neuigkeiten): Link in der Kopfzeile, Zurück-Taste schließt sie.
  const [hash, setHash] = useState(() => (typeof window === "undefined" ? "" : window.location.hash));
  useEffect(() => {
    const onHash = () => {
      setHash(window.location.hash);
      window.scrollTo(0, 0);
    };
    window.addEventListener("hashchange", onHash);
    return () => window.removeEventListener("hashchange", onHash);
  }, []);
  const [selected, setSelected] = useState(() => new Set(["seo", "media"]));
  const [target, setTarget] = useState("linux/amd64");
  const [notice, setNotice] = useState(null);

  // Paket zur Auswahl
  const [pkg, setPkg] = useState(null);
  const [pkgLoading, setPkgLoading] = useState(false);
  const [pkgError, setPkgError] = useState(null);
  const [missing, setMissing] = useState(null); // {combination, buildable}: gültig, aber noch nicht gebaut
  const [selectTry, setSelectTry] = useState(0);

  // Build bei Bedarf (ADR-015)
  const [build, buildDispatch] = useReducer(buildReducer, initialBuild);
  const buildAbort = useRef(null);

  // Auslieferung / Deploy
  const [delivery, setDelivery] = useState("ssh");
  const [dep, setDep] = useState({
    host: "",
    port: "",
    user: "",
    auth: "key", // key | password
    password: "",
    privateKey: "",
    keyFile: "", // nur Anzeige: Name der gewählten Datei
    remoteDir: "styrixa",
    docroot: "/httpdocs",
    appPort: 8080,
    publicUrl: "https://",
    tls: "explicit",
  });
  const [tried, setTried] = useState(0); // Anzahl erfolgloser Versuche (0 = Hinweise noch nicht zeigen)
  const errorsRef = useRef(null);
  const deployBtnRef = useRef(null);
  const [deploy, dispatch] = useReducer(deployReducer, initialDeploy);
  const [confirmed, setConfirmed] = useState(null); // {keyType, compared} für die Erledigt-Liste
  // Nur im Speicher dieser Seite, nie in localStorage:
  const pins = useRef(new Map()); // bestätigte Fingerprints je Ziel (pinKey)
  const pending = useRef(null); // Anfrage inkl. Zugangsdaten bis zum Ende des Ablaufs
  const deployAbort = useRef(null);
  const headingRef = useRef(null);
  const firstView = useRef(true);

  /* ---- Katalog laden ---- */
  useEffect(() => {
    const ac = new AbortController();
    setCatalogError(null);
    getCatalog(ac.signal)
      .then((c) => {
        setCatalog(c);
        setSelected((s) => normalize(s, c.modules));
        setTarget((t) => (c.targets.includes(t) ? t : c.targets[0]));
      })
      .catch((e) => {
        if (e.name === "AbortError") return;
        setCatalogError(e.status === 503 ? "Katalog derzeit nicht verfügbar" : e.message);
      });
    return () => ac.abort();
  }, [catalogTry]);

  /* ---- Paket zur Auswahl (entprellt, vorherige Anfrage abbrechen) ---- */
  useEffect(() => {
    if (!catalog || !target) return;
    const ac = new AbortController();
    setPkgLoading(true);
    setPkgError(null);
    const t = setTimeout(() => {
      selectPackage(selected, target, ac.signal)
        .then((p) => {
          const missingPkg = p.status === "missing";
          setPkg(missingPkg ? null : p);
          setMissing(missingPkg ? p : null);
          setPkgLoading(false);
        })
        .catch((e) => {
          if (e.name === "AbortError") return;
          setPkg(null);
          setMissing(null);
          setPkgError(e.message);
          setPkgLoading(false);
        });
    }, SELECT_DEBOUNCE_MS);
    return () => {
      clearTimeout(t);
      ac.abort();
    };
  }, [catalog, selected, target, selectTry]);

  /* ---- Build bei Bedarf: andere Auswahl → Anzeige zurücksetzen (der Bau läuft weiter) ---- */
  useEffect(() => {
    buildAbort.current?.abort();
    buildDispatch({ type: "reset" });
  }, [selected, target]);

  /* ---- Build bei Bedarf: Stand abfragen, bis das Paket bereit ist ---- */
  useEffect(() => {
    if (build.phase === "ready") {
      setSelectTry((n) => n + 1); // Paket neu zuordnen
      return;
    }
    if (!build.id || (build.phase !== "queued" && build.phase !== "building")) return;
    const ac = new AbortController();
    buildAbort.current = ac;
    const t = setTimeout(() => {
      getBuild(build.id, ac.signal)
        .then((s) => buildDispatch({ type: "status", status: s }))
        .catch((e) => {
          if (e.name === "AbortError") return;
          buildDispatch({ type: "error", message: buildErrorMessage(e) });
        });
    }, BUILD_POLL_MS);
    return () => {
      clearTimeout(t);
      ac.abort();
    };
  }, [build]);

  useEffect(() => () => buildAbort.current?.abort(), []);

  useEffect(() => () => deployAbort.current?.abort(), []);

  // Neues Paket → laufendes Deploy-Ergebnis gehört nicht mehr dazu
  useEffect(() => {
    resetDeploy();
  }, [pkg?.id]);

  // Fertig → Schritt 3
  useEffect(() => {
    if (deploy.phase === "done") setStep(3);
  }, [deploy.phase]);

  const modules = catalog?.modules ?? [];
  const targets = catalog?.targets ?? [];
  const groups = useMemo(() => groupModules(modules), [modules]);
  const activeModules = modules.filter((m) => selected.has(m.id));
  const preset = catalog ? activePreset(selected, modules) : null;
  const depLocked = deploy.phase === "running" || deploy.phase === "confirm";
  const avail = availability(pkg ?? missing);
  const building = isBuilding(build.phase);
  const canFinish = delivery === "download" ? !!pkg : deploy.phase === "done";
  const view = step === 3 && !canFinish ? 2 : step === 2 && !pkg ? 1 : step;
  const deployErrors = useMemo(() => validateDeploy(delivery, dep, target), [delivery, dep, target]);

  // Schrittwechsel: nach oben, Fokus auf die Überschrift (Tastatur und Screenreader)
  useEffect(() => {
    if (firstView.current) {
      firstView.current = false;
      return;
    }
    window.scrollTo(0, 0);
    headingRef.current?.focus();
  }, [view]);

  // Fehlende Angaben: Hinweisliste in den Blick holen (mobil steht sie unter dem Formular)
  useEffect(() => {
    if (tried) errorsRef.current?.focus();
  }, [tried]);

  function toggle(mod) {
    if (mod.required || depLocked) return;
    const r = toggleSelection(selected, mod.id, modules);
    setSelected(r.selected);
    setNotice(r.notice);
  }

  function orderBuild() {
    if (isBuilding(build.phase)) return;
    buildAbort.current?.abort();
    const ac = new AbortController();
    buildAbort.current = ac;
    buildDispatch({ type: "start" });
    startBuild(selected, target, ac.signal)
      .then((s) => buildDispatch({ type: "status", status: s }))
      .catch((e) => {
        if (e.name === "AbortError") return;
        buildDispatch({ type: "error", message: buildErrorMessage(e) });
      });
  }

  function applyPreset(id) {
    if (depLocked) return;
    setSelected(presetSelection(id, modules));
    setNotice(null);
  }

  function goTo(n) {
    if (depLocked) return;
    setStep(n);
  }

  function dropCredentials() {
    pending.current = null;
  }

  function resetDeploy() {
    deployAbort.current?.abort();
    deployAbort.current = null;
    dropCredentials();
    setConfirmed(null);
    dispatch({ type: "reset" });
  }

  const setD = (k) => (e) => setDep((d) => ({ ...d, [k]: e.target.value }));

  // POST /api/packages/{id}/deploy → Server-Sent Events
  function runDeploy(body) {
    deployAbort.current?.abort();
    const ac = new AbortController();
    deployAbort.current = ac;
    const live = (fn) => (d) => {
      if (!ac.signal.aborted) fn(d);
    };
    apiStreamDeploy(
      pkg.id,
      body,
      {
        log: live((d) => dispatch({ type: "log", level: d.level, msg: d.msg, step: d.step })),
        identity: live((d) => dispatch({ type: "identity", identity: d })),
        result: live((d) => {
          dropCredentials();
          dispatch({ type: "result", result: d });
        }),
        error: live((d) => {
          dropCredentials();
          dispatch({ type: "error", message: d.message });
        }),
      },
      ac.signal
    )
      .then(() => {
        if (!ac.signal.aborted) dispatch({ type: "end" });
      })
      .catch((e) => {
        if (ac.signal.aborted || e.name === "AbortError") return;
        dropCredentials();
        dispatch({ type: "error", message: e.message });
      });
  }

  function startDeploy() {
    if (deployErrors.length) setTried((n) => n + 1);
    if (!pkg || deployErrors.length || depLocked) return;
    const pin = pins.current.get(pinKey(delivery, dep.host, dep.port));
    const body = deployBody(delivery, dep, pin);
    pending.current = body;
    // Zugangsdaten sofort aus dem Formular entfernen
    setDep((d) => ({ ...d, password: "", privateKey: "", keyFile: "" }));
    setTried(0);
    setConfirmed(null);
    dispatch({ type: "start" });
    runDeploy(body);
  }

  function confirmIdentity(acknowledged, compared) {
    const id = deploy.identity;
    const body = pending.current;
    if (!id || !body || (id.mismatch && !acknowledged)) return;
    const t = body.target;
    pins.current.set(pinKey(t.method, t.host, t.port), id.fingerprint);
    const next = { ...body, target: { ...t, fingerprint: id.fingerprint } };
    pending.current = next;
    setConfirmed({ keyType: id.keyType, kind: id.kind, compared });
    dispatch({ type: "confirm", acknowledged });
    runDeploy(next);
  }

  function cancelIdentity() {
    dropCredentials();
    dispatch({ type: "cancel" });
    // Der Auslöser ist während der Prüfung gesperrt – nach dem Neuzeichnen zurück dorthin
    setTimeout(() => deployBtnRef.current?.focus(), 0);
  }

  /* ---- Neuigkeiten (F.2): eigene Ansicht über #neuigkeiten, der Zustand der Factory bleibt erhalten ---- */
  if (hash === NEWS_HASH) {
    return (
      <Shell env={env} onLogout={onLogout} news="current">
        <News />
      </Shell>
    );
  }

  /* ---- Lade- und Fehlerzustand des Katalogs ---- */
  if (!catalog) {
    return (
      <Shell env={env} onLogout={onLogout} news>
        <main className="mx-auto flex max-w-md flex-col items-center gap-4 px-6 py-32 text-center">
          {catalogError ? (
            <>
              <AlertTriangle aria-hidden="true" className="h-8 w-8 text-warn" />
              <p className="text-lg font-semibold" role="alert">{catalogError}</p>
              <p className="text-sm text-slate-600">Die Paketliste konnte nicht geladen oder geprüft werden.</p>
              <button onClick={() => setCatalogTry((n) => n + 1)} className={btnSecondary}>
                <RotateCcw aria-hidden="true" className="h-4 w-4" /> Erneut versuchen
              </button>
            </>
          ) : (
            <>
              <Loader2 aria-hidden="true" className="h-8 w-8 animate-spin text-accent" />
              <p className="text-sm text-slate-600" role="status">Lade signierten Paket-Katalog …</p>
            </>
          )}
        </main>
      </Shell>
    );
  }

  const deliveryInfo = DELIVERY.find((d) => d.id === delivery);
  const tunnel =
    delivery === "ssh" && dep.host
      ? `ssh -L 8080:127.0.0.1:${Number(dep.appPort) || 8080} ${dep.user}@${dep.host}${dep.port ? " -p " + dep.port : ""}`
      : "";

  return (
    <Shell env={env} onLogout={onLogout} news step={view} locked={depLocked} canGo={(n) => n < view} onStep={goTo}>
      <main className="mx-auto flex max-w-[1200px] flex-col gap-8 px-4 pt-6 pb-12 md:px-8 md:pt-10 md:pb-14 lg:flex-row lg:items-start">
        {view === 1 && (
          <>
            <section className="flex min-w-0 flex-col gap-8 lg:flex-1">
              <div>
                <h1 ref={headingRef} tabIndex={-1} className={h1Cls}>Was soll dein CMS können?</h1>
                <p className={leadCls}>
                  Starte mit einer Vorlage oder wähle einzelne Funktionen. Du bekommst ein fertiges, geprüftes Programm –
                  nichts muss kompiliert oder eingerichtet werden.
                </p>
              </div>

              <div>
                <h2 className={h2Small}>Schnellstart</h2>
                <div className="grid grid-cols-[repeat(auto-fit,minmax(220px,1fr))] gap-4">
                  {PRESETS.map((p) => {
                    const on = preset === p.id;
                    return (
                      <button
                        key={p.id}
                        type="button"
                        aria-pressed={on}
                        disabled={depLocked}
                        onClick={() => applyPreset(p.id)}
                        className={[
                          "flex flex-col gap-2 rounded-[14px] p-5 text-left",
                          on ? "border-2 border-accent bg-accent-light p-[19px]" : "border border-line bg-white hover:border-slate-400",
                        ].join(" ")}
                      >
                        <span className="flex items-center justify-between gap-2">
                          <span className="text-base font-semibold">{p.label}</span>
                          {on && <CheckIcon className="h-5 w-5 text-accent" />}
                        </span>
                        <span className={`text-sm leading-normal ${on ? "text-slate-700" : "text-slate-600"}`}>{p.desc}</span>
                      </button>
                    );
                  })}
                </div>
              </div>

              {groups.always.length > 0 && (
                <div>
                  <h2 className={h2Small}>Immer dabei</h2>
                  <ul className="flex flex-wrap gap-3">
                    {groups.always.map((m) => (
                      <li key={m.id} className="flex flex-wrap items-center gap-2 rounded-[10px] border border-line bg-white px-3.5 py-2.5 text-sm">
                        <Lock aria-hidden="true" className="h-4 w-4 text-slate-500" />
                        <strong className="font-semibold">{moduleLabel(m)}</strong>
                        <span className="text-slate-600">{moduleMeta(m.id).desc}</span>
                      </li>
                    ))}
                  </ul>
                </div>
              )}

              <div>
                <h2 className={h2Small} id="choose-h">Dazu wählen</h2>
                {notice && (
                  <p role="status" className="mb-3 flex items-start gap-2 rounded-xl border border-amber-200 bg-warn-bg p-3 text-sm text-amber-900">
                    <AlertTriangle aria-hidden="true" className="mt-0.5 h-4 w-4 shrink-0 text-warn" />
                    {notice}
                  </p>
                )}
                <div className="grid grid-cols-[repeat(auto-fit,minmax(260px,1fr))] gap-3" role="group" aria-labelledby="choose-h">
                  {groups.optional.map((m) => (
                    <ModuleCard key={m.id} mod={m} modules={modules} on={selected.has(m.id)} disabled={depLocked} onToggle={() => toggle(m)} />
                  ))}
                  {groups.extensions.map((m) => (
                    <ModuleCard key={m.id} mod={m} modules={modules} on={selected.has(m.id)} disabled={depLocked} onToggle={() => toggle(m)} extension />
                  ))}
                </div>
              </div>
            </section>

            <aside className={`${card} flex min-w-0 flex-col gap-5 p-6 lg:sticky lg:top-6 lg:w-[360px] lg:shrink-0`} aria-labelledby="sum-h">
              <div>
                <h2 id="sum-h" className="mb-1 font-display text-xl font-bold">Dein CMS</h2>
                <p className="text-sm text-slate-600">
                  {activeModules.length} Funktionen · Version {pkg?.release ?? catalog.release}
                </p>
              </div>
              <ul className="flex flex-col gap-2.5 text-[15px]">
                {activeModules.map((m) => (
                  <li key={m.id} className="flex justify-between gap-3">
                    <span>{moduleLabel(m)}</span>
                    {m.required && <span className="text-[13px] text-slate-600">immer dabei</span>}
                  </li>
                ))}
              </ul>
              <label className="flex flex-col gap-1.5 text-sm font-medium">
                Server-Typ
                <select value={target} onChange={(e) => setTarget(e.target.value)} disabled={depLocked} className={inputCls}>
                  {targets.map((t) => (
                    <option key={t} value={t}>{targetMeta(t).option}</option>
                  ))}
                </select>
              </label>
              <ul className="flex flex-col gap-2 rounded-[10px] bg-green-50 p-3.5 text-sm text-green-800">
                {["Signiert und geprüft", "Kein Cookie-Banner nötig", "Läuft mit unter 20 MB Arbeitsspeicher"].map((t) => (
                  <li key={t} className="flex items-center gap-2">
                    <CheckIcon className="h-4 w-4 shrink-0 text-ok" />
                    {t}
                  </li>
                ))}
              </ul>
              {!pkgLoading && <Availability state={avail} />}
              {pkgError && <ErrorBox>{pkgError}</ErrorBox>}
              {build.phase !== "idle" && !pkg && <BuildProgress build={build} />}
              {pkg || avail !== "build" ? (
                <button type="button" className={btnPrimary} disabled={!pkg || pkgLoading} onClick={() => setStep(2)}>
                  {pkgLoading && <Loader2 aria-hidden="true" className="h-5 w-5 animate-spin" />}
                  Weiter zur Auslieferung
                </button>
              ) : (
                <button type="button" className={btnPrimary} disabled={pkgLoading || building || depLocked} onClick={orderBuild}>
                  {(pkgLoading || building) && <Loader2 aria-hidden="true" className="h-5 w-5 animate-spin" />}
                  {building ? "Wird gebaut …" : build.phase === "failed" ? "Erneut versuchen" : "Paket bauen lassen"}
                </button>
              )}
              <TechDetails pkg={pkg} target={target} release={catalog.release} activeModules={activeModules} />
            </aside>
          </>
        )}

        {view === 2 && (
          <>
            <section className="flex min-w-0 flex-col gap-7 lg:flex-1">
              <div>
                <h1 ref={headingRef} tabIndex={-1} className={h1Cls}>Wo soll dein CMS laufen?</h1>
                <p className={leadCls}>
                  {delivery === "download"
                    ? "Du lädst die signierte Datei herunter und installierst sie selbst auf deinem Server."
                    : "Die Factory spielt es direkt auf deinen Server. Deine Zugangsdaten werden nur für diese Übertragung verwendet und nicht gespeichert."}
                </p>
              </div>

              <fieldset disabled={depLocked} className="m-0 border-0 p-0">
                <legend className={h2Small}>Ziel</legend>
                <div className="grid grid-cols-[repeat(auto-fit,minmax(220px,1fr))] gap-4">
                  {DELIVERY.map((d) => {
                    const on = d.id === delivery;
                    return (
                      <label
                        key={d.id}
                        className={[
                          "flex cursor-pointer flex-col gap-2 rounded-[14px] p-5",
                          on ? "border-2 border-accent bg-accent-light p-[19px]" : "border border-line bg-white hover:border-slate-400",
                        ].join(" ")}
                      >
                        <span className="flex flex-wrap items-center justify-between gap-2">
                          <span className="flex items-center gap-2.5">
                            <input
                              type="radio"
                              name="ziel"
                              value={d.id}
                              checked={on}
                              onChange={() => {
                                setDelivery(d.id);
                                resetDeploy();
                                setTried(0);
                                setDep((x) => ({ ...x, port: "" }));
                              }}
                              className="h-[18px] w-[18px] accent-accent"
                            />
                            <strong className="text-base">{d.label}</strong>
                          </span>
                          {d.badge && (
                            <span className="rounded-full bg-accent px-2 py-0.5 text-xs font-semibold text-white">{d.badge}</span>
                          )}
                        </span>
                        <span className={`text-sm leading-normal ${on ? "text-slate-700" : "text-slate-600"}`}>{d.sub}</span>
                      </label>
                    );
                  })}
                </div>
              </fieldset>

              {delivery !== "download" && (
                <ConnectionForm delivery={delivery} dep={dep} setDep={setDep} setD={setD} locked={depLocked} />
              )}

              {delivery !== "download" && (
                <p className="flex gap-3 rounded-xl border border-amber-200 bg-warn-bg p-4 text-sm leading-normal text-amber-900">
                  <AlertTriangle aria-hidden="true" className="mt-0.5 h-5 w-5 shrink-0 text-warn" />
                  <span>
                    Vor der Übertragung zeigen wir dir den Fingerabdruck des Servers. Vergleiche ihn mit dem Wert aus deinem
                    Hoster-Panel – nur so ist sicher, dass du mit deinem eigenen Server verbunden bist.
                  </span>
                </p>
              )}

              {delivery === "ftp" && (
                <p className="flex gap-3 rounded-xl border border-amber-200 bg-warn-bg p-4 text-sm leading-normal text-amber-900">
                  <AlertTriangle aria-hidden="true" className="mt-0.5 h-5 w-5 shrink-0 text-warn" />
                  <span>
                    Der Document-Root wird vom STYRIXA CMS übernommen – eine bestehende Website vorher sichern. Eine
                    vorhandene .htaccess wird gesichert, eine vorhandene Datenbank nie überschrieben.
                  </span>
                </p>
              )}

              {deploy.logs.length > 0 && <Progress phase={deploy.phase} logs={deploy.logs} error={deploy.error} />}
            </section>

            <aside className={`${card} flex min-w-0 flex-col gap-[18px] p-6 lg:sticky lg:top-6 lg:w-[360px] lg:shrink-0`} aria-labelledby="sum-h">
              <h2 id="sum-h" className="font-display text-xl font-bold">Zusammenfassung</h2>
              <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-2.5 text-sm">
                <dt className="text-slate-600">Funktionen</dt>
                <dd className="flex flex-wrap items-center gap-x-1">
                  {activeModules.length} ·
                  <button type="button" onClick={() => goTo(1)} disabled={depLocked} className="-my-3 min-h-11 px-1 text-accent underline hover:text-accent-hover disabled:text-slate-500">
                    ändern
                  </button>
                </dd>
                <dt className="text-slate-600">Server-Typ</dt>
                <dd>{targetMeta(target).option.replace(/ \(.*\)$/, "")}</dd>
                <dt className="text-slate-600">Ziel</dt>
                <dd>{deliveryInfo.summary}</dd>
                {delivery !== "download" && dep.publicUrl.replace(/^https?:\/\/?/, "") && (
                  <>
                    <dt className="text-slate-600">Website</dt>
                    <dd className="break-all">{dep.publicUrl.replace(/^https?:\/\//, "")}</dd>
                  </>
                )}
                {delivery === "download" && pkg && (
                  <>
                    <dt className="text-slate-600">Größe</dt>
                    <dd>{formatSize(pkg.size)}</dd>
                  </>
                )}
              </dl>
              {delivery !== "download" && (
                <p className="rounded-[10px] bg-slate-50 p-3.5 text-sm leading-normal text-slate-700">
                  Bereits installiert? Dann wird nur das Programm erneuert. Inhalte, Benutzer und Einstellungen bleiben erhalten.
                </p>
              )}
              {tried > 0 && deployErrors.length > 0 && (
                <div ref={errorsRef} tabIndex={-1} role="alert" className="rounded-[10px] border border-red-200 bg-red-50 p-3.5 text-sm text-red-800">
                  <p className="mb-1 font-semibold">Bitte noch ergänzen:</p>
                  <ul className="list-disc space-y-1 pl-5">
                    {deployErrors.map((e) => <li key={e}>{e}</li>)}
                  </ul>
                </div>
              )}
              {delivery === "download" ? (
                pkg && (
                  <a href={pkg.downloadUrl} download={pkg.file} onClick={() => setStep(3)} className={btnPrimary}>
                    Herunterladen
                  </a>
                )
              ) : (
                <button ref={deployBtnRef} type="button" className={btnPrimary} onClick={startDeploy} disabled={depLocked}>
                  {depLocked && <Loader2 aria-hidden="true" className="h-5 w-5 animate-spin" />}
                  {depLocked ? "Wird übertragen …" : deploy.phase === "error" ? "Erneut versuchen" : "Verbinden und prüfen"}
                </button>
              )}
              <button type="button" className={btnSecondary} onClick={() => goTo(1)} disabled={depLocked}>
                Zurück
              </button>
            </aside>
          </>
        )}

        {view === 3 && delivery !== "download" && deploy.result && (
          <Finished
            headingRef={headingRef}
            result={deploy.result}
            logs={deploy.logs}
            confirmed={confirmed}
            host={dep.host}
            tunnel={tunnel}
          />
        )}

        {view === 3 && delivery === "download" && pkg && (
          <DownloadFinished headingRef={headingRef} pkg={pkg} target={target} count={activeModules.length} onBack={() => goTo(2)} />
        )}
      </main>

      {deploy.phase === "confirm" && deploy.identity && (
        <IdentityDialog identity={deploy.identity} host={dep.host} onConfirm={confirmIdentity} onCancel={cancelIdentity} />
      )}
    </Shell>
  );
}

/* ------------------------- Rahmen ------------------------- */
// news: Link „Neuigkeiten“ in der Kopfzeile (nur nach der Anmeldung); "current" auf der Seite selbst.
export function Shell({ env = "local", onLogout, news, step, locked, canGo, onStep, children }) {
  return (
    <div className="min-h-screen bg-surface font-sans text-ink antialiased">
      {ENV_TEXT[env] && (
        <div role="note" className="bg-orange-400 px-4 py-2 text-center text-sm font-semibold text-ink md:px-8">
          {ENV_TEXT[env]}
        </div>
      )}
      <header className="on-dark bg-ink px-4 text-white md:px-8">
        <div className="mx-auto flex min-h-16 max-w-[1200px] flex-wrap items-center gap-x-6 gap-y-2 py-2">
          <div className="flex items-center gap-2.5">
            <span aria-hidden="true" className="h-[22px] w-[22px] rotate-45 rounded border-2 border-cyan-400" />
            <span className="font-display text-lg font-bold tracking-wide">
              STYRIXA <span className="font-medium text-cyan-300">Factory</span>
            </span>
          </div>
          {step && (
            <nav aria-label="Fortschritt" className="ml-auto">
              <ol className="flex flex-wrap gap-1 md:gap-2">
                {STEPS.map((label, i) => {
                  const n = i + 1;
                  const current = n === step;
                  const done = n < step;
                  const inner = (
                    <>
                      <span
                        aria-hidden="true"
                        className={[
                          "flex h-[22px] w-[22px] shrink-0 items-center justify-center rounded-full text-xs",
                          current ? "bg-accent text-white" : done ? "bg-ok text-white" : "border border-slate-500",
                        ].join(" ")}
                      >
                        {done ? <Check className="h-3 w-3" strokeWidth={3} /> : n}
                      </span>
                      <span className={current ? "" : "sr-only md:not-sr-only"}>
                        {label}
                        {done && <span className="sr-only"> (erledigt)</span>}
                      </span>
                    </>
                  );
                  const pill = "flex min-h-11 items-center gap-2 rounded-full px-3 text-sm";
                  return (
                    <li key={label}>
                      {current ? (
                        <span aria-current="step" className={`${pill} bg-white font-semibold text-ink`}>{inner}</span>
                      ) : done && canGo(n) && !locked ? (
                        <button type="button" onClick={() => onStep(n)} className={`${pill} text-slate-300 hover:bg-white/10 hover:text-white`}>
                          {inner}
                        </button>
                      ) : (
                        <span className={`${pill} text-slate-300`}>{inner}</span>
                      )}
                    </li>
                  );
                })}
              </ol>
            </nav>
          )}
          {(news || onLogout) && (
            <div className={`${step ? "" : "ml-auto "}flex flex-wrap items-center gap-1`}>
              {news && (
                <a
                  href={NEWS_HASH}
                  aria-current={news === "current" ? "page" : undefined}
                  className={`inline-flex min-h-11 items-center gap-2 rounded-xl px-3 text-sm font-medium no-underline hover:bg-white/10 hover:text-white ${news === "current" ? "bg-white/10 text-white" : "text-slate-200"}`}
                >
                  <Newspaper aria-hidden="true" className="h-4 w-4" /> Neuigkeiten
                </a>
              )}
              {onLogout && (
                <button
                  type="button"
                  onClick={onLogout}
                  className="inline-flex min-h-11 items-center gap-2 rounded-xl px-3 text-sm font-medium text-slate-200 hover:bg-white/10 hover:text-white"
                >
                  <LogOut aria-hidden="true" className="h-4 w-4" /> Abmelden
                </button>
              )}
            </div>
          )}
        </div>
      </header>

      {children}

      <footer className="border-t border-line py-6 text-center text-xs text-slate-600">
        STYRIXA Digital Technology Studio · Graz
      </footer>
    </div>
  );
}

/* ------------------------- Schritt 1 ------------------------- */
function ModuleCard({ mod, modules, on, disabled, onToggle, extension }) {
  const meta = moduleMeta(mod.id);
  const needs = (mod.requires ?? [])
    .map((id) => modules.find((m) => m.id === id))
    .filter((m) => m && !m.required)
    .map(moduleLabel);
  const descId = `mod-${mod.id}-desc`;
  return (
    <label
      className={[
        "flex cursor-pointer items-start gap-3.5 rounded-xl bg-white",
        extension ? "col-span-full" : "",
        on ? "border-2 border-accent p-[15px]" : extension ? "border border-dashed border-accent p-4" : "border border-line p-4 hover:border-slate-400",
        disabled ? "cursor-not-allowed opacity-70" : "",
      ].join(" ")}
    >
      <input
        type="checkbox"
        checked={on}
        disabled={disabled}
        onChange={onToggle}
        aria-describedby={descId}
        className="mt-0.5 h-5 w-5 shrink-0 accent-accent"
      />
      <span className="flex flex-col gap-1">
        <span className="flex flex-wrap items-center gap-2">
          <strong className="text-[15px]">{moduleLabel(mod)}</strong>
          {extension && (
            <span className="rounded-full bg-cyan-100 px-2 py-0.5 text-xs font-semibold text-accent-hover">Erweiterung</span>
          )}
        </span>
        <span id={descId} className="text-sm leading-snug text-slate-600">
          {meta.desc}
          {needs.length > 0 && <span className="text-accent"> Braucht {needs.join(" und ")}</span>}
        </span>
      </span>
    </label>
  );
}

function TechDetails({ pkg, target, release, activeModules }) {
  return (
    <details className="text-[13px] text-slate-600">
      <summary className="flex min-h-11 cursor-pointer items-center">Technische Details</summary>
      <dl className="mt-1 grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 font-mono text-xs leading-relaxed">
        <dt>Paket</dt>
        <dd className="break-all">{pkg?.id ?? "—"}</dd>
        <dt>Datei</dt>
        <dd className="break-all">{pkg?.file ?? "—"}</dd>
        <dt>Größe</dt>
        <dd>{pkg ? formatSize(pkg.size) : "—"}</dd>
        <dt>SHA-256</dt>
        <dd className="break-all">{pkg?.sha256 ?? "—"}</dd>
        <dt>Release</dt>
        <dd>{pkg?.release ?? release}</dd>
        <dt>Plattform</dt>
        <dd>{target} · CGO_ENABLED=0</dd>
        <dt>Module</dt>
        <dd className="break-all">{activeModules.map((m) => `mod_${m.id}`).join(" ")}</dd>
      </dl>
    </details>
  );
}

/* ---------------------- Build bei Bedarf (ADR-015) ---------------------- */
function Availability({ state }) {
  if (!state) return null;
  if (state === "unavailable") return <ErrorBox>{AVAILABILITY_TEXT.unavailable}</ErrorBox>;
  const ready = state === "ready";
  return (
    <p
      className={[
        "flex items-center gap-2 self-start rounded-full px-3 py-1 text-sm font-semibold",
        ready ? "bg-green-50 text-green-800" : "bg-accent-light text-accent-hover",
      ].join(" ")}
    >
      {ready ? <CheckIcon className="h-4 w-4 text-ok" /> : <Clock aria-hidden="true" className="h-4 w-4" />}
      {AVAILABILITY_TEXT[state]}
    </p>
  );
}

function BuildProgress({ build }) {
  if (build.phase === "failed") return <ErrorBox>{build.message}</ErrorBox>;
  const steps = buildSteps(build.phase);
  return (
    <div className="flex flex-col gap-3 rounded-[10px] border border-line bg-surface p-3.5">
      <p role="status" aria-live="polite" className="text-sm font-medium">
        {build.message}
      </p>
      <progress
        max={100}
        value={build.progress}
        aria-label="Fortschritt des Baus"
        className="h-2 w-full overflow-hidden rounded-full [&::-moz-progress-bar]:bg-accent [&::-webkit-progress-bar]:bg-slate-200 [&::-webkit-progress-value]:bg-accent"
      >
        {build.progress} %
      </progress>
      <ol className="flex flex-col gap-1.5 text-sm">
        {steps.map((st) => (
          <li key={st.id} className="flex items-center gap-2" aria-current={st.state === "current" ? "step" : undefined}>
            {st.state === "done" ? (
              <CheckIcon className="h-4 w-4 shrink-0 text-ok" />
            ) : st.state === "current" ? (
              <Loader2 aria-hidden="true" className="h-4 w-4 shrink-0 animate-spin text-accent" />
            ) : (
              <span aria-hidden="true" className="h-4 w-4 shrink-0 rounded-full border-2 border-slate-300" />
            )}
            <span className={st.state === "todo" ? "text-slate-600" : "font-medium"}>{st.label}</span>
          </li>
        ))}
      </ol>
      <p className="text-[13px] text-slate-600">
        Neue Zusammenstellungen werden einmal gebaut und signiert, danach sind sie sofort verfügbar. Lass die Seite
        einfach offen – es geht automatisch weiter.
      </p>
    </div>
  );
}

/* ------------------------- Schritt 2 ------------------------- */
function Field({ label, hint, children }) {
  return (
    <label className="flex flex-col gap-1.5 text-sm font-medium">
      {label}
      {children}
      {hint && <span className="text-[13px] font-normal text-slate-600">{hint}</span>}
    </label>
  );
}

function ConnectionForm({ delivery, dep, setDep, setD, locked }) {
  const ssh = delivery === "ssh";
  const useKey = ssh && dep.auth === "key";
  return (
    <fieldset disabled={locked} className={`${card} m-0 flex min-w-0 flex-col gap-[18px] p-5 md:p-6`}>
      <legend className="float-left mb-0 w-full text-lg font-semibold">Verbindung zum Server</legend>
      <div className="grid grid-cols-[repeat(auto-fit,minmax(240px,1fr))] gap-4">
        <Field label="Server-Adresse">
          <input value={dep.host} onChange={setD("host")} placeholder={ssh ? "z. B. server.kunde.at" : "z. B. ftp.kunde.at"}
            autoComplete="off" spellCheck={false} className={inputCls} />
        </Field>
        <Field label="Benutzer">
          <input value={dep.user} onChange={setD("user")} placeholder={ssh ? "z. B. deploy" : ""} autoComplete="off"
            spellCheck={false} className={inputCls} />
        </Field>
        <Field label={ssh ? "Adresse der Website (optional)" : "Adresse der Website"}
          hint="Unter dieser Adresse öffnest du danach die Einrichtung.">
          <input value={dep.publicUrl} onChange={setD("publicUrl")} inputMode="url" spellCheck={false} className={inputCls} />
        </Field>
        {ssh ? (
          <Field label="Anmeldung">
            <select value={dep.auth} onChange={setD("auth")} className={inputCls}>
              <option value="key">SSH-Schlüssel (empfohlen)</option>
              <option value="password">Passwort</option>
            </select>
          </Field>
        ) : (
          <Field label="Verschlüsselung">
            <select value={dep.tls} onChange={setD("tls")} className={inputCls}>
              <option value="explicit">FTPS – explizites TLS (Port 21)</option>
              <option value="implicit">FTPS – implizites TLS (Port 990)</option>
            </select>
          </Field>
        )}
      </div>

      {useKey ? (
        <KeyInput dep={dep} setDep={setDep} />
      ) : (
        <Field label="Passwort">
          <input type="password" value={dep.password} onChange={setD("password")} autoComplete="new-password" className={inputCls} />
        </Field>
      )}

      <details className="border-t border-line pt-2">
        <summary className="flex min-h-11 cursor-pointer items-center text-sm font-semibold text-slate-700">
          {ssh ? "Erweitert: Port, Ordner, interner Port" : "Erweitert: Port, Ordner"}
        </summary>
        <div className="mt-3 grid grid-cols-[repeat(auto-fit,minmax(200px,1fr))] gap-4">
          <Field label={ssh ? "SSH-Port" : "FTP-Port"}>
            <input value={dep.port} onChange={setD("port")} inputMode="numeric"
              placeholder={ssh ? "22" : dep.tls === "implicit" ? "990" : "21"} className={inputCls} />
          </Field>
          {ssh ? (
            <>
              <Field label="App-Ordner" hint="relativ zum Home-Ordner">
                <input value={dep.remoteDir} onChange={setD("remoteDir")} spellCheck={false} className={inputCls} />
              </Field>
              <Field label="Interner Port">
                <input value={dep.appPort} onChange={setD("appPort")} inputMode="numeric" className={inputCls} />
              </Field>
            </>
          ) : (
            <Field label="Document-Root">
              <input value={dep.docroot} onChange={setD("docroot")} spellCheck={false} className={inputCls} />
            </Field>
          )}
        </div>
      </details>
    </fieldset>
  );
}

// Privater Schlüssel: Datei-Auswahl, Einfügen oder Hineinziehen – oder neu
// erzeugen (D.3). Der Inhalt bleibt im Speicher dieser Seite und geht nur an
// die factory-api; nie localStorage, nie Server-Speicher (CLAUDE.md Regel 6).
const GENERATED_LABEL = `${KEY_FILENAME} (neu erzeugt)`;

function KeyInput({ dep, setDep }) {
  const fileRef = useRef(null);
  const [problem, setProblem] = useState(null);
  const [over, setOver] = useState(false);
  const [publicLine, setPublicLine] = useState(""); // nur die öffentliche Zeile, nicht geheim
  const [busy, setBusy] = useState(false);
  const loadedGenerated = dep.keyFile === GENERATED_LABEL && dep.privateKey !== "";

  async function load(file) {
    setProblem(null);
    if (!file) return;
    if (file.size > MAX_KEY_BYTES) {
      setProblem("Die Datei ist zu groß für einen SSH-Schlüssel.");
      return;
    }
    const text = (await file.text()).trim();
    if (/^(ssh-|ecdsa-)/.test(text) || file.name.endsWith(".pub")) {
      setProblem("Das ist der öffentliche Schlüssel (.pub). Bitte die Datei ohne .pub wählen.");
      return;
    }
    // Die gesicherte Datei des eben erzeugten Schlüssels: Anleitung bleibt stehen.
    if (file.name !== KEY_FILENAME) setPublicLine("");
    setDep((d) => ({ ...d, privateKey: text, keyFile: file.name }));
  }

  async function generate() {
    setProblem(null);
    setBusy(true);
    try {
      if (!(await canGenerate())) {
        setProblem(deployKeyHelp.unsupported);
        return;
      }
      const k = await generateDeployKey();
      setPublicLine(k.publicLine);
      setDep((d) => ({ ...d, privateKey: k.privateKey, keyFile: GENERATED_LABEL }));
    } catch {
      setProblem(deployKeyHelp.unsupported);
    } finally {
      setBusy(false);
    }
  }

  function clear() {
    setProblem(null);
    setPublicLine("");
    setDep((d) => ({ ...d, privateKey: "", keyFile: "" }));
    if (fileRef.current) fileRef.current.value = "";
  }

  return (
    <div className="flex flex-col gap-2">
      <span className="text-sm font-medium" id="key-label">Privater SSH-Schlüssel</span>
      <div
        onDragOver={(e) => {
          e.preventDefault();
          setOver(true);
        }}
        onDragLeave={() => setOver(false)}
        onDrop={(e) => {
          e.preventDefault();
          setOver(false);
          load(e.dataTransfer.files?.[0]);
        }}
        className={`flex flex-col gap-3 rounded-[10px] border border-dashed p-3.5 ${over ? "border-accent bg-accent-light" : "border-slate-400 bg-slate-50"}`}
      >
        {dep.keyFile ? (
          <div className="flex flex-wrap items-center gap-3">
            <CheckIcon className="h-5 w-5 text-ok" />
            <span className="min-w-0 text-sm break-all">
              Schlüssel geladen: <strong>{dep.keyFile}</strong>
            </span>
            <button type="button" onClick={clear} className={btnSecondary}>Entfernen</button>
          </div>
        ) : (
          <>
            <div className="flex flex-wrap items-center gap-3">
              <button type="button" onClick={() => fileRef.current?.click()} className={btnSecondary}>Datei wählen</button>
              <span className="min-w-0 text-sm text-slate-600">
                oder hier einfügen bzw. hineinziehen · z. B. <code className="text-[13px] break-all">~/.ssh/styrixa_deploy</code> (ohne .pub)
              </span>
            </div>
            <input ref={fileRef} type="file" className="sr-only" tabIndex={-1} aria-hidden="true"
              onChange={(e) => load(e.target.files?.[0])} />
            <textarea
              value={dep.privateKey}
              onChange={(e) => setDep((d) => ({ ...d, privateKey: e.target.value, keyFile: "" }))}
              rows={3}
              aria-labelledby="key-label"
              spellCheck={false}
              autoComplete="off"
              placeholder="-----BEGIN OPENSSH PRIVATE KEY-----"
              className={`${inputCls} font-mono text-xs`}
            />
            <div className="flex flex-col gap-1.5 border-t border-slate-300 pt-3">
              <button type="button" onClick={generate} disabled={busy} data-lotse="ssh-key-generate"
                aria-describedby="key-generate-hint" className={`${btnSecondary} self-start`}>
                {busy ? <Loader2 aria-hidden="true" className="h-[18px] w-[18px] animate-spin" /> : <KeyRound aria-hidden="true" className="h-[18px] w-[18px]" />}
                Schlüssel für mich erzeugen
              </button>
              <span id="key-generate-hint" className="text-[13px] text-slate-600">{deployKeyHelp.generateHint}</span>
            </div>
          </>
        )}
      </div>
      {problem && <p role="alert" className="text-sm text-red-700">{problem}</p>}
      <p className="text-[13px] text-slate-600">{deployKeyHelp.fieldHint}</p>
      {publicLine && (
        <GeneratedKey publicLine={publicLine} privateKey={loadedGenerated ? dep.privateKey : ""} keyMissing={!dep.privateKey} />
      )}
    </div>
  );
}

function CopyButton({ text, label = "Kopieren", describedBy }) {
  const [copied, setCopied] = useState(false);
  async function copy() {
    try {
      await navigator.clipboard.writeText(text);
      setCopied(true);
      setTimeout(() => setCopied(false), 1500);
    } catch {
      /* Zwischenablage nicht verfügbar – Text ist markierbar */
    }
  }
  return (
    <button type="button" onClick={copy} aria-describedby={describedBy} className={`${btnSecondary} shrink-0`}>
      {copied ? <CheckIcon className="h-[18px] w-[18px]" /> : <Copy aria-hidden="true" className="h-[18px] w-[18px]" />}
      <span aria-live="polite">{copied ? "Kopiert" : label}</span>
    </button>
  );
}

// Neu erzeugter Schlüssel: öffentliche Zeile mit Anleitung, privater Schlüssel
// als Datei zum Sichern (Blob-URL, sofort wieder freigegeben).
function GeneratedKey({ publicLine, privateKey, keyMissing }) {
  const h = deployKeyHelp;
  const [saved, setSaved] = useState(false);
  function download() {
    const url = URL.createObjectURL(new Blob([privateKey], { type: "application/octet-stream" }));
    const a = document.createElement("a");
    a.href = url;
    a.download = KEY_FILENAME;
    document.body.appendChild(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 0);
    setSaved(true);
  }
  const cmd = authorizedKeysCommand(publicLine);
  return (
    <div className="mt-1 flex flex-col gap-4 rounded-[10px] border border-line bg-white p-3.5 md:p-4" data-lotse="ssh-key-generated">
      <div className="flex flex-col gap-1.5">
        <span className="text-sm font-medium" id="pub-label">{h.publicLabel}</span>
        <div className="flex flex-wrap items-start gap-2">
          <code aria-labelledby="pub-label" className="min-w-0 flex-[1_1_240px] rounded-[10px] bg-slate-100 px-3 py-2.5 font-mono text-xs break-all select-all">
            {publicLine}
          </code>
          <CopyButton text={publicLine} describedBy="pub-label" />
        </div>
        <span className="text-[13px] text-slate-600">{h.publicHint}</span>
      </div>

      {privateKey ? (
        <div className="flex flex-col gap-2 rounded-[10px] border border-amber-300 bg-amber-50 p-3 text-sm text-amber-900">
          <p className="flex items-start gap-2 font-semibold">
            <AlertTriangle aria-hidden="true" className="mt-0.5 h-4 w-4 shrink-0" /> {h.keepTitle}
          </p>
          <p className="leading-relaxed">{h.keep}</p>
          <p className="leading-relaxed">{h.secret}</p>
          <button type="button" onClick={download} data-lotse="ssh-key-download" className={`${btnSecondary} self-start`}>
            {saved ? <CheckIcon className="h-[18px] w-[18px] text-ok" /> : <Download aria-hidden="true" className="h-[18px] w-[18px]" />}
            {saved ? `${KEY_FILENAME} erneut herunterladen` : `${KEY_FILENAME} herunterladen`}
          </button>
        </div>
      ) : (
        keyMissing && <p className="text-[13px] text-slate-600">{h.reloadHint}</p>
      )}

      <details className="border-t border-line pt-2" open>
        <summary className="flex min-h-11 cursor-pointer items-center text-sm font-semibold text-slate-700">{h.pleskTitle}</summary>
        <ol className="mt-1 flex list-decimal flex-col gap-2 pl-5 text-sm leading-relaxed">
          {h.pleskSteps.map((st) => (
            <li key={st}>{st}</li>
          ))}
        </ol>
      </details>
      <details className="border-t border-line pt-2">
        <summary className="flex min-h-11 cursor-pointer items-center text-sm font-semibold text-slate-700">{h.terminalTitle}</summary>
        <p className="mt-1 text-sm leading-relaxed" id="cmd-label">{h.terminal}</p>
        <div className="mt-2 flex flex-wrap items-start gap-2">
          <code className="min-w-0 flex-[1_1_240px] rounded-[10px] bg-slate-100 px-3 py-2.5 font-mono text-xs break-all select-all">{cmd}</code>
          <CopyButton text={cmd} label="Befehl kopieren" describedBy="cmd-label" />
        </div>
      </details>
    </div>
  );
}

function Progress({ phase, logs, error }) {
  const ref = useRef(null);
  useEffect(() => {
    if (ref.current) ref.current.scrollTop = ref.current.scrollHeight;
  }, [logs]);
  const color = { ok: "text-green-800", warn: "text-amber-800", error: "text-red-700", info: "text-slate-700" };
  return (
    <div className={`${card} flex flex-col gap-3 p-5 md:p-6`}>
      <h2 className="flex items-center gap-2 text-lg font-semibold">
        {phase === "running" && <Loader2 aria-hidden="true" className="h-5 w-5 animate-spin text-accent" />}
        {phase === "error" ? "Übertragung fehlgeschlagen" : phase === "running" ? "Übertragung läuft" : "Protokoll"}
      </h2>
      {phase === "error" && error && <ErrorBox>{error}</ErrorBox>}
      <div ref={ref} role="log" aria-live="polite" className="max-h-56 overflow-y-auto rounded-[10px] bg-slate-50 p-3 font-mono text-xs leading-relaxed">
        {logs.map((l, i) => (
          <div key={i} className={`break-words ${color[l.level] || "text-slate-700"}`}>
            <span className="text-slate-600">{l.t} </span>
            {l.msg}
          </div>
        ))}
      </div>
    </div>
  );
}

export function ErrorBox({ children }) {
  return (
    <p role="alert" className="flex items-start gap-2 rounded-[10px] border border-red-200 bg-red-50 p-3 text-sm text-red-800">
      <AlertTriangle aria-hidden="true" className="mt-0.5 h-4 w-4 shrink-0" />
      <span className="min-w-0 break-words">{children}</span>
    </p>
  );
}

/* ------------------- Server-Identität prüfen ------------------- */
function IdentityDialog({ identity, host, onConfirm, onCancel }) {
  const ref = useRef(null);
  const ssh = identity.kind === "ssh-host-key";
  const [ack, setAck] = useState(false);
  const [input, setInput] = useState("");
  const cmp = compareFingerprint(input, identity.fingerprint);
  const blocked = (identity.mismatch && !ack) || cmp === "mismatch";
  const cmd = ssh ? hostKeyCheckCommand(identity.keyType) : "";

  // Natives <dialog>: Fokusfalle, Escape und Hintergrund-Sperre ohne eigenes Skript
  useEffect(() => {
    const d = ref.current;
    d?.showModal();
    d?.querySelector("#fp-compare")?.focus();
    return () => {
      if (d?.open) d.close();
    };
  }, []);

  return (
    <dialog
      ref={ref}
      aria-labelledby="id-title"
      onCancel={(e) => {
        e.preventDefault();
        onCancel();
      }}
      className="m-auto max-h-[calc(100dvh-1rem)] w-[calc(100%-1rem)] max-w-[720px] overflow-y-auto rounded-2xl bg-white p-0 text-ink backdrop:bg-ink/70"
    >
      <div className="flex flex-col gap-5 p-5 md:p-6">
        <div className="flex items-start gap-3.5">
          <div className={`flex h-11 w-11 shrink-0 items-center justify-center rounded-xl ${identity.mismatch ? "bg-red-50" : "bg-accent-light"}`}>
            {identity.mismatch ? (
              <AlertTriangle aria-hidden="true" className="h-[22px] w-[22px] text-red-700" />
            ) : (
              <Shield aria-hidden="true" className="h-[22px] w-[22px] text-accent" />
            )}
          </div>
          <div className="min-w-0 flex-1">
            <h2 id="id-title" className="mb-1.5 font-display text-2xl font-bold">
              {identity.mismatch ? "Der Fingerabdruck hat sich geändert" : ssh ? "Ist das wirklich dein Server?" : "Ist das wirklich dein Webspace?"}
            </h2>
            <p className="text-[15px] leading-relaxed text-slate-600">
              {identity.mismatch
                ? "Er weicht vom zuletzt bestätigten Wert ab. Das kann ein Serverwechsel sein – oder ein Angriff. Nur fortfahren, wenn dein Hoster die Änderung bestätigt."
                : "Jeder Server hat einen eindeutigen Fingerabdruck. Stimmt er mit dem Wert bei deinem Hoster überein, bist du sicher verbunden."}
            </p>
          </div>
          <button type="button" onClick={onCancel} aria-label="Schließen" className="-mt-2 -mr-2 flex h-11 w-11 shrink-0 items-center justify-center rounded-xl text-slate-600 hover:bg-slate-100 hover:text-ink">
            <X aria-hidden="true" className="h-5 w-5" />
          </button>
        </div>

        <div className="flex flex-col gap-1.5 rounded-xl bg-ink p-4 text-white">
          <span className="text-[13px] text-cyan-200">
            {ssh ? "Fingerabdruck" : "Zertifikat"} von {host}
            {identity.keyType ? ` · Typ ${identity.keyType}` : ""}
          </span>
          <code className="font-mono text-[15px] leading-normal break-all">{identity.fingerprint}</code>
        </div>

        <div className="text-sm leading-relaxed text-slate-700">
          <strong className="mb-1 block">Wo finde ich den Vergleichswert?</strong>
          {ssh ? (
            <>
              Im Hoster-Panel bei den SSH-Angaben deines Servers
              {cmd && (
                <>
                  {" "}– oder in der Web-Konsole mit
                  <br />
                  <code className="rounded-md bg-slate-100 px-1.5 py-0.5 text-[13px] break-all">{cmd}</code>
                </>
              )}
            </>
          ) : (
            "Im Hoster-Panel bei den FTP- bzw. SSL-Angaben deines Webspace (SHA-256-Fingerabdruck des Zertifikats)."
          )}
        </div>

        <div className="flex flex-col gap-1.5">
          <label htmlFor="fp-compare" className="text-sm font-medium">
            Wert aus dem Panel einfügen (optional, wir vergleichen für dich)
          </label>
          <input
            id="fp-compare"
            value={input}
            onChange={(e) => setInput(e.target.value)}
            aria-describedby={cmp !== "empty" ? "fp-result" : undefined}
            aria-invalid={cmp === "mismatch" || undefined}
            spellCheck={false}
            autoComplete="off"
            className={`${inputCls} font-mono text-sm ${cmp === "match" ? "border-2 border-ok" : cmp === "mismatch" ? "border-2 border-red-700" : ""}`}
          />
          {cmp !== "empty" && (
            <p id="fp-result" role="status" className={`flex items-center gap-2 text-sm font-semibold ${cmp === "match" ? "text-ok" : "text-red-700"}`}>
              {cmp === "match" ? <CheckIcon /> : <AlertTriangle aria-hidden="true" className="h-4 w-4" />}
              {cmp === "match" ? "Stimmt Zeichen für Zeichen überein" : "Stimmt nicht überein – nicht übertragen, frag deinen Hoster."}
            </p>
          )}
        </div>

        {identity.mismatch && (
          <label className="flex items-start gap-3 rounded-xl border border-red-200 bg-red-50 p-3.5 text-sm text-red-800">
            <input type="checkbox" checked={ack} onChange={(e) => setAck(e.target.checked)} className="mt-0.5 h-5 w-5 shrink-0 accent-red-700" />
            Ich habe den neuen Fingerabdruck mit meinem Hoster abgeglichen und will trotzdem fortfahren.
          </label>
        )}

        <div className="flex flex-wrap gap-3">
          <button
            type="button"
            disabled={blocked}
            onClick={() => onConfirm(identity.mismatch ? ack : false, cmp === "match")}
            className={`${btnPrimary} flex-[1_1_260px]`}
          >
            {identity.mismatch ? "Trotzdem vertrauen – übertragen" : "Ja, übereinstimmend – übertragen"}
          </button>
          <button type="button" onClick={onCancel} className={`${btnSecondary} min-h-12 flex-[1_1_160px] md:flex-[0_1_160px]`}>
            Abbrechen
          </button>
        </div>
        <p className="text-[13px] leading-normal text-slate-600">
          Passt der Wert nicht, brich ab und frag deinen Hoster. Dann wird nichts übertragen.
        </p>
      </div>
    </dialog>
  );
}

/* ------------------------- Schritt 3 ------------------------- */
function Finished({ headingRef, result, logs, confirmed, host, tunnel }) {
  const installUrl = result.url ? result.url.replace(/\/$/, "") + "/install" : "";
  const done = doneSteps(logs);
  const list = [{ label: "Paket geprüft", detail: "Signatur und Prüfsumme gültig" }];
  for (const d of done) {
    list.push(d);
    if (d.step === "connect" && confirmed) {
      list.push({
        label: "Server-Identität bestätigt",
        detail: [confirmed.keyType, confirmed.compared ? "stimmt überein" : "von dir bestätigt"].filter(Boolean).join(" · "),
      });
    }
  }
  if (confirmed && !done.some((d) => d.step === "connect")) {
    list.splice(1, 0, { label: "Server-Identität bestätigt", detail: confirmed.compared ? "stimmt überein" : "von dir bestätigt" });
  }

  return (
    <>
      <section className="flex min-w-0 flex-col gap-6 lg:flex-1">
        <div>
          <h1 ref={headingRef} tabIndex={-1} className={h1Cls}>Dein CMS läuft.</h1>
          <p className={leadCls}>Jetzt nur noch einrichten: Website-Name und dein Admin-Konto. Das dauert etwa eine Minute.</p>
        </div>

        {result.installCode && <InstallCode code={result.installCode} />}

        <SetupSteps />

        {installUrl ? (
          <div className="flex flex-wrap gap-3">
            <a href={installUrl} target="_blank" rel="noreferrer" className={`${btnPrimary} max-w-full break-all`}>
              <ExternalLink aria-hidden="true" className="h-5 w-5 shrink-0" />
              Einrichtung öffnen: {installUrl.replace(/^https?:\/\//, "")}
            </a>
          </div>
        ) : (
          tunnel && (
            <div className={`${card} flex flex-col gap-2 p-5`}>
              <h2 className="text-base font-semibold">Einrichtung ohne eigene Adresse öffnen</h2>
              <p className="text-sm text-slate-600">Auf deinem Computer im Terminal ausführen, dann im Browser <code>http://127.0.0.1:8080/install</code> öffnen:</p>
              <pre className="overflow-x-auto rounded-[10px] bg-slate-100 p-3 font-mono text-[13px]">{tunnel}</pre>
            </div>
          )
        )}

        {result.hints?.length > 0 && (
          <div className="flex gap-3 rounded-xl border border-amber-200 bg-warn-bg p-4 text-sm leading-normal text-amber-900">
            <AlertTriangle aria-hidden="true" className="mt-0.5 h-5 w-5 shrink-0 text-warn" />
            <ul className="min-w-0 space-y-1 break-words">
              {result.hints.map((h) => <li key={h}>{h}</li>)}
            </ul>
          </div>
        )}

        <details className={`${card} rounded-xl px-4 py-1`}>
          <summary className="flex min-h-11 cursor-pointer items-center text-sm font-semibold text-slate-700">
            Für Fachleute: Protokoll{Object.keys(result.snippets ?? {}).length > 0 && " und Webserver-Hinweis"}
          </summary>
          <div className="flex flex-col gap-3 pb-4">
            <p className="text-[13px] text-slate-600">Release {result.release}{host && ` · Server ${host}`}</p>
            <div className="max-h-64 overflow-y-auto rounded-[10px] bg-slate-50 p-3 font-mono text-xs leading-relaxed text-slate-700">
              {logs.map((l, i) => (
                <div key={i} className="break-words">
                  <span className="text-slate-600">{l.t} </span>
                  {l.msg}
                </div>
              ))}
            </div>
            {Object.entries(result.snippets ?? {}).map(([name, text]) => (
              <div key={name}>
                <p className="mb-1 text-[13px] font-semibold">{name === "caddy" ? "Caddy" : name === "nginx" ? "nginx" : name}-Konfiguration</p>
                <pre className="overflow-x-auto rounded-[10px] bg-slate-100 p-3 font-mono text-xs">{text}</pre>
              </div>
            ))}
          </div>
        </details>
      </section>

      <aside className={`${card} flex min-w-0 flex-col gap-[18px] p-6 lg:sticky lg:top-6 lg:w-[360px] lg:shrink-0`} aria-labelledby="done-h">
        <h2 id="done-h" className="font-display text-xl font-bold">Erledigt</h2>
        <DoneList items={list} />
      </aside>
    </>
  );
}

function DownloadFinished({ headingRef, pkg, target, count, onBack }) {
  const exe = target.startsWith("windows/") ? "styrixa.exe" : "./styrixa";
  return (
    <>
      <section className="flex min-w-0 flex-col gap-6 lg:flex-1">
        <div>
          <h1 ref={headingRef} tabIndex={-1} className={h1Cls}>Fast geschafft.</h1>
          <p className={leadCls}>
            Entpacke die Datei auf deinem Server und starte das Programm. Danach richtest du Website-Name und Admin-Konto im Browser ein.
          </p>
        </div>
        <div className={`${card} flex flex-col gap-3 p-5 md:p-6`}>
          <h2 className="text-lg font-semibold">Auf dem Server</h2>
          <pre className="overflow-x-auto rounded-[10px] bg-slate-100 p-3 font-mono text-[13px] leading-relaxed">
            {`tar -xzf ${pkg.file}\n${exe} --addr :8080`}
          </pre>
          <p className="text-sm leading-normal text-slate-600">
            Den Einrichtungs-Code legt das Programm beim ersten Start in der Datei <code>install-code</code> im Datenordner ab – der
            Pfad steht in der Startmeldung. Dann <code>http://server:8080/install</code> öffnen.
          </p>
        </div>
        <SetupSteps />
        <div className="flex flex-wrap gap-3">
          <a href={pkg.downloadUrl} download={pkg.file} className={btnSecondary}>Nochmals herunterladen</a>
          <button type="button" onClick={onBack} className={btnSecondary}>Zurück</button>
        </div>
      </section>
      <aside className={`${card} flex min-w-0 flex-col gap-[18px] p-6 lg:sticky lg:top-6 lg:w-[360px] lg:shrink-0`} aria-labelledby="done-h">
        <h2 id="done-h" className="font-display text-xl font-bold">Erledigt</h2>
        <DoneList
          items={[
            { label: "Zusammengestellt", detail: `${count} Funktionen · ${targetMeta(target).option.replace(/ \(.*\)$/, "")}` },
            { label: "Paket signiert und geprüft", detail: `${pkg.file} · ${formatSize(pkg.size)}` },
          ]}
        />
      </aside>
    </>
  );
}

function SetupSteps() {
  return (
    <ol className="grid grid-cols-[repeat(auto-fit,minmax(200px,1fr))] gap-4">
      {["Einrichtung öffnen", "Code eingeben", "Admin-Konto anlegen"].map((t, i) => (
        <li key={t} className={`${card} flex flex-col gap-1.5 rounded-[14px] p-[18px]`}>
          <span className="text-[13px] font-semibold text-accent">Schritt {i + 1}</span>
          <span className="text-[15px] leading-snug">{t}</span>
        </li>
      ))}
    </ol>
  );
}

function DoneList({ items }) {
  return (
    <ol className="flex flex-col gap-3.5">
      {items.map((it) => (
        <li key={it.label} className="flex items-start gap-3">
          <span aria-hidden="true" className="flex h-6 w-6 shrink-0 items-center justify-center rounded-full bg-ok text-white">
            <Check className="h-3.5 w-3.5" strokeWidth={3} />
          </span>
          <span className="flex min-w-0 flex-col gap-0.5">
            <span className="text-[15px] font-medium">{it.label}</span>
            {it.detail && <span className="text-[13px] break-words text-slate-600">{it.detail}</span>}
          </span>
        </li>
      ))}
    </ol>
  );
}

function InstallCode({ code }) {
  const [copied, setCopied] = useState(false);
  async function copy() {
    try {
      await navigator.clipboard.writeText(code);
      setCopied(true);
      setTimeout(() => setCopied(false), 1500);
    } catch {
      /* Zwischenablage nicht verfügbar – Code ist markierbar */
    }
  }
  return (
    <div className="flex flex-col gap-4 rounded-2xl border-2 border-accent bg-white p-5 md:p-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h2 className="text-lg font-semibold">Dein Einrichtungs-Code</h2>
        <span className="rounded-full bg-amber-100 px-2.5 py-1 text-[13px] font-semibold text-amber-800">Wird nur einmal angezeigt</span>
      </div>
      <div className="flex flex-wrap items-center gap-3">
        <code className="min-w-0 flex-[1_1_240px] rounded-xl bg-slate-100 px-4 py-4 text-center font-mono text-[clamp(18px,5.6vw,34px)] tracking-[0.04em] break-words select-all md:tracking-[0.08em]">
          {code}
        </code>
        <button type="button" onClick={copy} className={`${btnSecondary} min-h-12`}>
          {copied ? <CheckIcon className="h-[18px] w-[18px]" /> : <Copy aria-hidden="true" className="h-[18px] w-[18px]" />}
          <span aria-live="polite">{copied ? "Kopiert" : "Kopieren"}</span>
        </button>
      </div>
      <p className="text-sm leading-normal text-slate-600">Notiere den Code jetzt. Er funktioniert ein einziges Mal und ist danach wertlos.</p>
    </div>
  );
}
