// =============================================================================
// [19/21] VALIDATION — Framework de validation avec accumulation d'erreurs
// Appele par : tous les handlers [cmd/api/] et fonctions Validate*() [internal/data/]
// =============================================================================
// Collecte TOUTES les erreurs de validation avant de repondre (pas juste la premiere).
// Utilise par les handlers via validator.New() → v.Check() → v.Valid().

package validator

import (
	"regexp"
)

// regexp.MustCompile compile la regex au demarrage du programme (init time).
// "Must" = panic si regex invalide. C'est acceptable ici car une regex invalide
// est un bug du developpeur, pas une erreur runtime.
// Variable package-level : compilee une seule fois, reutilisee partout.
var (
	EmailRX = regexp.MustCompile("^[a-zA-Z0-9.!#$%&'*+\\/=?^_`{|}~-]+@[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(?:\\.[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*$")
)

// Pattern d'accumulation d'erreurs : on collecte TOUTES les erreurs de validation
// avant de repondre, plutot que de s'arreter a la premiere.
// La map associe un nom de champ ("email") a un message d'erreur.
type Validator struct {
	Errors map[string]string
}

// Go n'a pas de constructeurs comme Java/C++. La convention est une fonction New()
// qui retourne un POINTEUR (*Validator) car le struct sera modifie (ajout d'erreurs).
// make(map[string]string) est OBLIGATOIRE : en Go, une map non initialisee est nil
// et provoquerait un panic a la premiere ecriture (contrairement a Python/JS).
func New() *Validator {
	return &Validator{Errors: make(map[string]string)}
}

func (v *Validator) Valid() bool {
	return len(v.Errors) == 0
}

// Idiome Go pour verifier l'existence d'une cle dans une map :
// value, exists := map[key] retourne (valeur, bool).
// On evite d'ecraser une erreur existante pour garder le premier message.
func (v *Validator) AddError(key, message string) {
	if _, exists := v.Errors[key]; !exists {
		v.Errors[key] = message
	}
}

func (v *Validator) Check(ok bool, key, message string) {
	if !ok {
		v.AddError(key, message)
	}
}

// In, Matches, Unique sont des FONCTIONS (pas des methodes sur Validator).
// En Go, on prefere des fonctions standalone quand le comportement n'est pas
// lie a un struct specifique — plus reutilisable et testable.

// ...string est un parametre VARIADIC : accepte 0 ou N arguments string.
// A l'interieur de la fonction, list est une []string (slice).
// Permet d'appeler : In("comedy", "action", "comedy", "drama")
func In(value string, list ...string) bool {
	for i := range list {
		if value == list[i] {
			return true
		}
	}
	return false
}

func Matches(value string, rx *regexp.Regexp) bool {
	return rx.MatchString(value)
}

// Astuce avec map pour detecter les doublons en O(n) :
// on insere chaque valeur comme cle, puis on compare les tailles.
func Unique(values []string) bool {
	uniqueValues := make(map[string]bool)
	for _, value := range values {
		uniqueValues[value] = true
	}
	return len(values) == len(uniqueValues)
}
