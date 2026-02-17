// =============================================================================
// [18/21] TYPE RUNTIME — Type personnalise pour la duree des films
// Utilise par : Movie struct [internal/data/movies.go]
// =============================================================================
// Type custom base sur int32 avec JSON Marshal/Unmarshal personnalise.
// Illustre les concepts fondamentaux de Go : types custom, receivers, interfaces implicites.

package data

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// En Go, on peut creer un type personnalise a partir de n'importe quel type existant.
// Ici Runtime est base sur int32 mais c'est un TYPE DISTINCT — on ne peut pas
// melanger Runtime et int32 sans conversion explicite.
// L'interet : on peut attacher des METHODES a ce type (impossible sur int32 directement).
type Runtime int32

// En Go, les interfaces sont IMPLICITES : pas besoin de declarer "implements json.Marshaler".
// Il suffit que Runtime ait une methode MarshalJSON() ([]byte, error) pour satisfaire
// l'interface json.Marshaler. Le package encoding/json appellera automatiquement cette
// methode quand il rencontrera une valeur de type Runtime lors d'un json.Marshal().
//
// Receiver VALEUR (r Runtime) : on utilise une copie car on ne modifie pas r.
// Regle : receiver valeur si lecture seule, receiver pointeur si modification.
func (r Runtime) MarshalJSON() ([]byte, error) {
	jsonValue := fmt.Sprintf("%d mins", r)
	// strconv.Quote() entoure la string de guillemets doubles, necessaire pour
	// que le resultat soit un JSON string valide : "102 mins" et non 102 mins
	quotedJSONValue := strconv.Quote(jsonValue)
	return []byte(quotedJSONValue), nil
}

var ErrInvalidRuntimeFormat = errors.New("invalid runtime format")

// Receiver POINTEUR (*Runtime) OBLIGATOIRE ici car UnmarshalJSON doit MODIFIER la valeur.
// Avec un receiver valeur (r Runtime), on modifierait une COPIE qui serait jetee au return.
// Le * dans *r = Runtime(i) dereference le pointeur pour ecrire dans la valeur originale.
func (r *Runtime) UnmarshalJSON(jsonValue []byte) error {
	// On attend un JSON string au format "102 mins"
	unquotedJSONValue, err := strconv.Unquote(string(jsonValue))
	if err != nil {
		return ErrInvalidRuntimeFormat
	}

	parts := strings.Split(unquotedJSONValue, " ")
	if len(parts) != 2 || parts[1] != "mins" {
		return ErrInvalidRuntimeFormat
	}

	// strconv.ParseInt(string, base, bitSize) — base 10, stocke dans int32 (32 bits)
	i, err := strconv.ParseInt(parts[0], 10, 32)
	if err != nil {
		return ErrInvalidRuntimeFormat
	}

	// Runtime(i) convertit int64 en Runtime (type conversion explicite).
	// *r dereference le pointeur pour modifier la valeur pointee.
	*r = Runtime(i)
	return nil
}
