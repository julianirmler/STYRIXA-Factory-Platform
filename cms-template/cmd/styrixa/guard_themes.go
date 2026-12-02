//go:build mod_themes && !mod_design

package main

// Bewusster Compile-Fehler: Themes brauchen Design (Tokens, Schriften, Vorlage).
// Fehlermeldung: "undefined: ERROR_mod_themes_requires_mod_design"
var _ = ERROR_mod_themes_requires_mod_design
