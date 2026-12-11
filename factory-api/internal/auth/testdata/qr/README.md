Referenz-Matrizen für `qr_test.go`, einmalig erzeugt mit segno 1.6.6
(unabhängige Python-Implementierung, BSD) – nicht Teil des Builds:

    segno.make(data, mode="byte", error="m", boost_error=False, micro=False, mask=m)

Korrektur beim Erzeugen: segno 1.6.6 hängt bei bereits byte-ausgerichtetem
Bitstrom 8 zusätzliche Nullbits an (`8 - length % 8`). ISO/IEC 18004 7.4.10
verlangt nur das Auffüllen bis zur Codewortgrenze; dafür wurde
`encoder.write_padding_bits` durch `(8 - length % 8) % 8` ersetzt.

Nur feste Masken: Die automatische Wahl bewertet segno ohne Format-/Versions-
information und mit eigener Zählweise; jede Maske ergibt ein gültiges Symbol.
Die Maskenwahl prüft `TestQRPenalty` / `TestQRAutoMask`.

Format je Datei: Zeile 1 Daten (hex), Zeile 2 „Version Maske“, danach die
Matrix ohne Ruhezone (`#` dunkel, `.` hell).
