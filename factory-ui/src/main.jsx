import { StrictMode, useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import { Loader2, RotateCcw } from "lucide-react";
import "./index.css";
import StyrixaFactoryConfigurator, { Shell } from "./StyrixaFactoryConfigurator.jsx";
import Login from "./Login.jsx";
import { getSession, logout, UNAUTHORIZED_EVENT } from "./lib/auth.js";

// Anmelde-Schranke (F.1): Zuerst fragt das UI die Sitzung ab. In „test“ und
// „prod“ erscheint ohne Sitzung die Anmeldung, in „local“ sofort die Factory.
function App() {
  const [s, setS] = useState({ phase: "loading", env: "local" });
  const [tryNo, setTryNo] = useState(0);

  useEffect(() => {
    const ac = new AbortController();
    getSession(ac.signal)
      .then((r) => setS({ phase: r.authenticated ? "ready" : "login", env: r.env }))
      .catch((e) => e.name !== "AbortError" && setS((x) => ({ ...x, phase: "error" })));
    return () => ac.abort();
  }, [tryNo]);

  // Sitzung abgelaufen → zurück zur Anmeldung (Zugangsdaten im Speicher fallen weg).
  useEffect(() => {
    const onUnauth = () => setS((x) => (x.env === "local" ? x : { ...x, phase: "login" }));
    window.addEventListener(UNAUTHORIZED_EVENT, onUnauth);
    return () => window.removeEventListener(UNAUTHORIZED_EVENT, onUnauth);
  }, []);

  if (s.phase === "login") return <Login env={s.env} onSuccess={(r) => setS({ phase: "ready", env: r.env })} />;
  if (s.phase === "ready") {
    const onLogout =
      s.env === "local"
        ? undefined
        : async () => {
            await logout();
            setS({ phase: "login", env: s.env });
          };
    return <StyrixaFactoryConfigurator env={s.env} onLogout={onLogout} />;
  }
  return (
    <Shell env={s.env}>
      <main className="mx-auto flex max-w-md flex-col items-center gap-4 px-6 py-32 text-center">
        {s.phase === "error" ? (
          <>
            <p className="text-lg font-semibold" role="alert">Die Factory ist gerade nicht erreichbar.</p>
            <button
              onClick={() => {
                setS((x) => ({ ...x, phase: "loading" }));
                setTryNo((n) => n + 1);
              }}
              className="inline-flex min-h-11 items-center justify-center gap-2 rounded-xl border border-slate-300 bg-white px-4 text-[15px] font-medium"
            >
              <RotateCcw aria-hidden="true" className="h-4 w-4" /> Erneut versuchen
            </button>
          </>
        ) : (
          <Loader2 aria-hidden="true" className="h-8 w-8 animate-spin text-accent" />
        )}
      </main>
    </Shell>
  );
}

createRoot(document.getElementById("root")).render(
  <StrictMode>
    <App />
  </StrictMode>
);
