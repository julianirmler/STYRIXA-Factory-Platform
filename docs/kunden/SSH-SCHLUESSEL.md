# SSH-Schlüssel für die Auslieferung

Stand: 13.12.2026 · gilt für die STYRIXA Factory mit der Auslieferung **Eigener Server (SSH)**.

Viele Server – auch Plesk – erlauben die Anmeldung per SSH nur mit einem **Schlüssel**, nicht mit einem Passwort. Die Factory meldet dann „ssh: unable to authenticate“. Sie brauchen dafür kein eigenes Programm: Die Factory erzeugt den Schlüssel für Sie.

Ein Schlüssel besteht aus zwei Teilen:

- **Öffentlicher Schlüssel** – eine Zeile `ssh-ed25519 … styrixa-deploy`. Nicht geheim. Sie kommt auf den Server.
- **Privater Schlüssel** – die Datei `styrixa-deploy.key`. Geheim. Sie bleibt bei Ihnen und wird bei jeder Auslieferung in der Factory geladen.

## Schlüssel erzeugen

1. In der Factory im Schritt **Ausliefern** „Eigener Server (SSH)“ wählen, Anmeldung „SSH-Schlüssel“.
2. Auf **Schlüssel für mich erzeugen** klicken. Der private Schlüssel steht danach schon im Feld.
3. Auf **styrixa-deploy.key herunterladen** klicken und die Datei sicher aufbewahren (z. B. im Passwort-Manager). **Die Factory speichert den Schlüssel nicht.** Ohne die Datei brauchen Sie für das nächste Update einen neuen Schlüssel.
4. Die öffentliche Zeile mit **Kopieren** übernehmen und am Server eintragen (siehe unten).
5. Zurück in der Factory: **Verbinden und prüfen**.

Der Schlüssel entsteht in Ihrem Browser. Er geht nur bei der Übertragung an die Factory und wird danach aus dem Formular gelöscht.

## Öffentlichen Schlüssel in Plesk eintragen

1. In Plesk **Websites & Domains** bei der Domain öffnen, auf der das CMS laufen soll.
2. Unter **Hosting & DNS → Hosting** (bzw. „Webhosting-Zugang“) **Zugriff auf den Server über SSH** auf `/bin/bash` stellen – nicht „chrooted“. Der Benutzername dort ist der **Benutzer** in der Factory.
3. **SSH-Schlüssel** (SSH Keys Manager) öffnen, **Schlüssel hinzufügen**, die Zeile einfügen und speichern.
4. Gibt es „SSH-Schlüssel“ nicht: im **Dateimanager** im obersten Ordner den Ordner `.ssh` anlegen (Rechte 700), darin die Datei `authorized_keys` (Rechte 600), die Zeile einfügen und speichern.

Die Bezeichnungen können je nach Plesk-Version und Sprache leicht abweichen.

## Oder mit einem SSH-Terminal

Haben Sie bereits SSH-Zugang (z. B. mit Passwort oder über das Terminal in Plesk), trägt dieser Befehl den Schlüssel ein. Die Factory zeigt ihn mit Ihrer Zeile fertig zum Kopieren an:

```bash
mkdir -p ~/.ssh && chmod 700 ~/.ssh && echo 'ssh-ed25519 AAAA… styrixa-deploy' >> ~/.ssh/authorized_keys && chmod 600 ~/.ssh/authorized_keys
```

## Spätere Updates

Für jedes Update in der Factory wieder **Datei wählen** und `styrixa-deploy.key` laden. Ist die Datei verloren: neuen Schlüssel erzeugen, neue Zeile am Server eintragen und die alte Zeile dort löschen.

## Sicherheit

- Geben Sie `styrixa-deploy.key` an niemanden weiter. Wer die Datei hat, kann sich an Ihrem Server anmelden.
- Verdacht, dass die Datei in falsche Hände geraten ist: die Zeile am Server löschen (Plesk → SSH-Schlüssel bzw. `authorized_keys`) und einen neuen Schlüssel erzeugen.
- Der Schlüssel hat keine Passphrase, weil die Factory sonst nicht damit arbeiten kann. Schützen Sie die Datei deshalb wie ein Passwort.
