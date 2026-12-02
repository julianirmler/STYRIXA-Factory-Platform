package main

import (
	"os"
	"strconv"
	"strings"
	"syscall"
)

// madvPageout fehlt im Paket syscall (Linux ≥ 5.4).
const madvPageout = 21

// trimBinary gibt im Servermodus die Seiten des eigenen Binaries ab, die nur
// der Start gebraucht hat (Migrationen, Template-Parsing, Initialisierung).
// Linux liest beim Zugriff auf eine Code-Seite Nachbarseiten mit (Read-around),
// deshalb wäre sonst fast das ganze Binary resident. MADV_RANDOM schaltet das
// für die nur lesbaren Abbildungen ab, MADV_PAGEOUT gibt die kalten Seiten
// zurück; was danach läuft, lädt der Kernel seitenweise nach. Nur Hinweise an
// den Kernel: Schlägt etwas fehl (alter Kernel, kein /proc), bleibt alles wie
// bisher. Beschreibbare Abbildungen (Daten, Heap) bleiben unberührt.
func trimBinary() {
	exe, err := os.Readlink("/proc/self/exe")
	if err != nil {
		return
	}
	maps, err := os.ReadFile("/proc/self/maps")
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(maps), "\n") {
		// 00400000-00c00000 r-xp 00000000 08:01 1234   /pfad/styrixa
		f := strings.Fields(line)
		if len(f) < 6 || strings.Join(f[5:], " ") != exe || len(f[1]) < 2 || f[1][1] != '-' {
			continue
		}
		lo, hi, ok := strings.Cut(f[0], "-")
		if !ok {
			continue
		}
		start, err1 := strconv.ParseUint(lo, 16, 64)
		end, err2 := strconv.ParseUint(hi, 16, 64)
		if err1 != nil || err2 != nil || end <= start {
			continue
		}
		for _, advice := range []uintptr{syscall.MADV_RANDOM, madvPageout} {
			syscall.Syscall(syscall.SYS_MADVISE, uintptr(start), uintptr(end-start), advice)
		}
	}
}
