// Hilfe zum Deploy-Schlüssel (Session D.3). Liegt bewusst in src/help/: Der
// Lotse (L.3) übernimmt diese Texte in sein Format, statt sie neu zu schreiben.

export const deployKeyHelp = {
  // Feldhinweise
  generateHint:
    "Kein Schlüssel zur Hand? Die Factory erzeugt hier in deinem Browser ein neues Schlüsselpaar – ohne Programm und ohne Terminal.",
  fieldHint: "Schlüssel ohne Passphrase. Er wird nach der Übertragung aus dem Formular gelöscht.",
  publicLabel: "Öffentlicher Schlüssel – gehört auf den Server",
  publicHint: "Diese Zeile ist nicht geheim. Trag sie beim Server ein, bevor du auf „Übertragen“ klickst.",
  keepTitle: "Privaten Schlüssel jetzt sichern",
  keep:
    "Der private Schlüssel steht schon im Feld oben. Lade ihn trotzdem als Datei herunter und bewahre sie gut auf: Für jedes spätere Update brauchst du genau diese Datei. Die Factory speichert den Schlüssel nicht – nach dem Schließen der Seite ist er weg.",
  secret: "Gib die Datei an niemanden weiter. Wer sie hat, kann sich an deinem Server anmelden.",
  reloadHint:
    "Der private Schlüssel wurde nach der Übertragung aus dem Formular gelöscht. Für einen neuen Versuch die gesicherte Datei styrixa-deploy.key über „Datei wählen“ laden.",
  unsupported:
    "Dein Browser kann keine Schlüssel erzeugen. Bitte aktualisiere ihn (Chrome, Edge, Firefox oder Safari in einer aktuellen Version) oder erzeuge den Schlüssel selbst mit ssh-keygen.",

  // Anleitung Plesk
  pleskTitle: "So trägst du den Schlüssel in Plesk ein",
  pleskSteps: [
    "Melde dich in Plesk an und öffne „Websites & Domains“ bei der Domain, auf der das CMS laufen soll.",
    "Öffne „Hosting & DNS“ → „Hosting“ bzw. „Webhosting-Zugang“ und stelle „Zugriff auf den Server über SSH“ auf /bin/bash (nicht „chrooted“). Den Benutzernamen dort trägst du oben bei „Benutzer“ ein.",
    "Öffne „SSH-Schlüssel“ (SSH Keys Manager), klicke auf „Schlüssel hinzufügen“, füge die Zeile oben ein und speichere.",
    "Gibt es „SSH-Schlüssel“ nicht: Öffne den Dateimanager, lege im obersten Ordner den Ordner .ssh an (Rechte 700) und darin die Datei authorized_keys (Rechte 600). Füge die Zeile in die Datei ein und speichere.",
    "Zurück in der Factory: Server-Adresse und Benutzer prüfen, dann „Übertragen“.",
  ],
  terminalTitle: "Oder: mit einem SSH-Terminal",
  terminal:
    "Hast du schon Zugang per SSH (z. B. mit Passwort oder über das Terminal in Plesk)? Dann trägt dieser eine Befehl den Schlüssel ein:",
};
