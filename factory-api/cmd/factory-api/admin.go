package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"

	"github.com/julianirmler/styrixa-factory-platform/factory-api/internal/auth"
)

// adminCommand: „factory-api admin create“ – legt das Admin-Konto an oder
// setzt es zurück (--replace). Das Passwort wird nur verdeckt abgefragt, nie
// als Argument oder Umgebungsvariable angenommen.
func adminCommand(args []string) int {
	if len(args) == 0 || args[0] != "create" {
		usageAdmin()
		return 2
	}
	fs := flag.NewFlagSet("admin create", flag.ContinueOnError)
	data := fs.String("data", "./data", "Ordner für Admin-Konto und Sitzungen")
	name := fs.String("name", "admin", "Benutzername")
	issuer := fs.String("issuer", "STYRIXA Factory", "Name in der Authenticator-App (z. B. „STYRIXA Factory Test“)")
	replace := fs.Bool("replace", false, "bestehendes Konto ersetzen (Passwort und 2FA zurücksetzen)")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	in := bufio.NewReader(os.Stdin)
	err := auth.CreateAdmin(auth.CreateOptions{
		Dir: *data, Name: *name, Issuer: *issuer, Replace: *replace, Params: auth.DefaultArgon2,
		In: in, Out: os.Stdout,
		ReadSecret: func(prompt string) (string, error) { return readHidden(in, os.Stdout, prompt) },
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "Fehler:", err)
		return 1
	}
	return 0
}

// readHidden liest eine Zeile ohne Echo. Ohne Terminal (Pipe) wird die Zeile
// einfach gelesen. Verdeckt per stty (Standardbibliothek statt golang.org/x/term).
func readHidden(in *bufio.Reader, out io.Writer, prompt string) (string, error) {
	fmt.Fprint(out, prompt)
	if isTerminal(os.Stdin) {
		if err := stty("-echo"); err != nil {
			return "", fmt.Errorf("Eingabe kann nicht verdeckt werden: %w", err)
		}
		// Abbruch mit Strg+C darf das Terminal nicht ohne Echo zurücklassen.
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, os.Interrupt)
		go func() {
			if _, ok := <-sig; ok {
				stty("echo")
				fmt.Fprintln(out)
				os.Exit(130)
			}
		}()
		defer func() {
			signal.Stop(sig)
			close(sig)
			stty("echo")
			fmt.Fprintln(out)
		}()
	}
	line, err := in.ReadString('\n')
	if err != nil && (line == "" || !errors.Is(err, io.EOF)) {
		return "", errors.New("keine Eingabe")
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func isTerminal(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

func stty(arg string) error {
	cmd := exec.Command("stty", arg)
	cmd.Stdin = os.Stdin
	return cmd.Run()
}
