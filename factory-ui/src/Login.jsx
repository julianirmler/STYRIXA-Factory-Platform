import React, { useEffect, useRef, useState } from "react";
import { Loader2, Lock } from "lucide-react";
import { btnPrimary, card, ErrorBox, h1Cls, inputCls, leadCls, Shell } from "./StyrixaFactoryConfigurator.jsx";
import { login, loginErrorMessage, validateLogin } from "./lib/auth.js";

/* Anmeldeseite (Session F.1) im D.2-Design. Ein Admin-Konto mit Passwort
   und Pflicht-2FA; der Code steht in einem einzigen Feld. */
export default function Login({ env, onSuccess }) {
  const [f, setF] = useState({ name: "", password: "", code: "" });
  const [errors, setErrors] = useState({});
  const [failure, setFailure] = useState(null);
  const [busy, setBusy] = useState(false);
  const nameRef = useRef(null);
  const ac = useRef(null);

  useEffect(() => {
    nameRef.current?.focus();
    return () => ac.current?.abort();
  }, []);

  const set = (k) => (e) => setF((s) => ({ ...s, [k]: e.target.value }));

  async function submit(e) {
    e.preventDefault();
    const errs = validateLogin(f);
    setErrors(errs);
    setFailure(null);
    if (Object.keys(errs).length) {
      document.getElementById(`login-${Object.keys(errs)[0]}`)?.focus();
      return;
    }
    setBusy(true);
    ac.current = new AbortController();
    try {
      const s = await login(f, ac.current.signal);
      onSuccess(s);
    } catch (err) {
      if (err.name === "AbortError") return;
      setFailure(loginErrorMessage(err));
      setF((s) => ({ ...s, code: "" })); // ein Code gilt nur einmal
      setBusy(false);
    }
  }

  const field = (id, label, input, hint) => (
    <div className="flex flex-col gap-1.5">
      <label htmlFor={`login-${id}`} className="text-sm font-medium">
        {label}
      </label>
      {input}
      {hint && (
        <span id={`login-${id}-hint`} className="text-[13px] text-slate-600">
          {hint}
        </span>
      )}
      {errors[id] && (
        <span id={`login-${id}-error`} className="text-[13px] font-medium text-red-700">
          {errors[id]}
        </span>
      )}
    </div>
  );
  const describedBy = (id, hint) => [hint && `login-${id}-hint`, errors[id] && `login-${id}-error`].filter(Boolean).join(" ") || undefined;

  return (
    <Shell env={env}>
      <main className="mx-auto flex w-full max-w-[440px] flex-col gap-6 px-4 pt-10 pb-14 md:pt-16">
        <div>
          <h1 className={h1Cls}>Anmelden</h1>
          <p className={leadCls}>Die Factory ist nur für angemeldete Betreiber zugänglich.</p>
        </div>

        <form noValidate onSubmit={submit} className={`${card} flex flex-col gap-4 p-5 md:p-6`}>
          {failure && <ErrorBox>{failure}</ErrorBox>}
          {field(
            "name",
            "Benutzername",
            <input
              ref={nameRef}
              id="login-name"
              name="username"
              autoComplete="username"
              autoCapitalize="none"
              spellCheck={false}
              className={inputCls}
              value={f.name}
              onChange={set("name")}
              aria-invalid={!!errors.name}
              aria-describedby={describedBy("name")}
              disabled={busy}
            />
          )}
          {field(
            "password",
            "Passwort",
            <input
              id="login-password"
              name="password"
              type="password"
              autoComplete="current-password"
              className={inputCls}
              value={f.password}
              onChange={set("password")}
              aria-invalid={!!errors.password}
              aria-describedby={describedBy("password")}
              disabled={busy}
            />
          )}
          {field(
            "code",
            "Code aus der Authenticator-App",
            <input
              id="login-code"
              name="code"
              autoComplete="one-time-code"
              inputMode="numeric"
              pattern="[0-9 ]*"
              maxLength={7}
              className={`${inputCls} font-mono tracking-[0.2em]`}
              value={f.code}
              onChange={set("code")}
              aria-invalid={!!errors.code}
              aria-describedby={describedBy("code", true)}
              disabled={busy}
            />,
            "6 Ziffern, ändert sich alle 30 Sekunden."
          )}
          <button type="submit" className={`${btnPrimary} mt-1 w-full`} disabled={busy}>
            {busy ? <Loader2 aria-hidden="true" className="h-5 w-5 animate-spin" /> : <Lock aria-hidden="true" className="h-5 w-5" />}
            {busy ? "Wird geprüft …" : "Anmelden"}
          </button>
          <p role="status" className="sr-only">
            {busy ? "Anmeldung wird geprüft" : ""}
          </p>
        </form>

        <details className="text-sm text-slate-700">
          <summary className="flex min-h-11 cursor-pointer items-center font-semibold">Hilfe zur Anmeldung</summary>
          <ol className="mt-2 flex list-decimal flex-col gap-2 pl-5 leading-relaxed">
            <li>Gib den Benutzernamen und das Passwort ein, die beim Einrichten am Server festgelegt wurden.</li>
            <li>
              Öffne deine Authenticator-App (z. B. Aegis, Google Authenticator oder 1Password) und tippe den aktuellen
              6-stelligen Code für „STYRIXA Factory“ ab. Jeder Code gilt nur einmal.
            </li>
            <li>Passt der Code nicht, prüfe die Uhrzeit deines Geräts – sie muss automatisch gestellt sein.</li>
          </ol>
          <p className="mt-3 leading-relaxed">
            Nach 5 Fehlversuchen ist die Anmeldung 15 Minuten gesperrt. Passwort oder 2FA vergessen? Das Konto lässt sich
            nur direkt am Server zurücksetzen (<code className="font-mono text-[13px]">factory-api admin create --replace</code>).
          </p>
        </details>
      </main>
    </Shell>
  );
}
