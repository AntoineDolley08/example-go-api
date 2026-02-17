// =============================================================================
// [6/21] HELPERS — Utilitaires partages par tous les handlers
// Appele par : tous les handlers (movies.go, users.go, tokens.go, healthcheck.go)
// Appelle : internal/validator, internal/jsonlog (via app.logger)
// =============================================================================
// Fonctions utilitaires reutilisees dans toute la couche HTTP :
//   - readIDParam()        — extraire l'ID de l'URL (/v1/movies/:id)
//   - writeJSON()          — serialiser et envoyer une reponse JSON
//   - readJSON()           — decoder et valider le body JSON d'une requete
//   - readString/CSV/Int() — lire les query parameters (?page=2&sort=-year)
//   - background()         — lancer une goroutine trackee par WaitGroup (emails, etc.)

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"example-api-go.antoinedolley/internal/validator"
	"github.com/julienschmidt/httprouter"
)

func (app *application) readIDParam(r *http.Request) (int64, error) {
	// httprouter stocke les parametres d'URL dans le CONTEXTE de la requete.
	// Pour /v1/movies/:id, ByName("id") retourne la valeur capturee.
	params := httprouter.ParamsFromContext(r.Context())

	id, err := strconv.ParseInt(params.ByName("id"), 10, 64)
	if err != nil || id < 1 {
		return 0, errors.New("invalid id parameter")
	}

	return id, nil
}

// TYPE ALIAS pour ameliorer la lisibilite. envelope est une map[string]interface{}.
// Utilise pour le pattern "envelope" dans les reponses JSON :
// {"movie": {...}} au lieu de retourner l'objet directement.
// interface{} (ou "any" en Go 1.18+) accepte n'importe quel type de valeur.
type envelope map[string]interface{}

func (app *application) writeJSON(w http.ResponseWriter, status int, data envelope, headers http.Header) error {
	// MarshalIndent pour du JSON indente lisible. En production, on pourrait
	// utiliser json.Marshal (sans indentation) pour des reponses plus legeres.
	js, err := json.MarshalIndent(data, "", "\t")
	if err != nil {
		return err
	}

	js = append(js, '\n')

	for key, value := range headers {
		w.Header()[key] = value
	}

	// L'ORDRE est important : Set headers → WriteHeader → Write body.
	// Apres WriteHeader, les headers ne peuvent plus etre modifies.
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(js)

	return nil
}

func (app *application) readJSON(w http.ResponseWriter, r *http.Request, dst interface{}) error {
	// MaxBytesReader LIMITE la taille du body a 1 Mo. Protection contre les
	// attaques DoS qui envoient des bodies enormes pour saturer la memoire.
	maxBytes := 1_048_576
	r.Body = http.MaxBytesReader(w, r.Body, int64(maxBytes))

	// DisallowUnknownFields rejette les champs JSON non mappes au struct destination.
	// Securite : empeche le client d'envoyer des champs non prevus.
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()

	err := dec.Decode(dst)
	if err != nil {
		// errors.As vs errors.Is :
		// - errors.Is(err, target) : compare avec une VALEUR d'erreur (sentinelle)
		// - errors.As(err, &target) : fait une TYPE ASSERTION + unwrap la chaine d'erreurs
		// errors.As est comme un "type switch" qui fonctionne meme avec des erreurs wrappees.
		// Il remplit automatiquement la variable target avec l'erreur du bon type.
		var syntaxError *json.SyntaxError
		var unmarshalTypeError *json.UnmarshalTypeError
		var invalidUnmarshalError *json.InvalidUnmarshalError

		switch {
		case errors.As(err, &syntaxError):
			return fmt.Errorf("body contains badly-formed JSON (at character %d)", syntaxError.Offset)

		case errors.Is(err, io.ErrUnexpectedEOF):
			return errors.New("body contains badly-formed JSON")

		case errors.As(err, &unmarshalTypeError):
			if unmarshalTypeError.Field != "" {
				return fmt.Errorf("body contains incorrect JSON type for field %q", unmarshalTypeError.Field)
			}
			return fmt.Errorf("body contains incorrect JSON type (at character %d)", unmarshalTypeError.Offset)

		case errors.Is(err, io.EOF):
			return errors.New("body must not be empty")

		case strings.HasPrefix(err.Error(), "json: unknown field "):
			fieldName := strings.TrimPrefix(err.Error(), "json: unknown field ")
			return fmt.Errorf("body contains unknown key %s", fieldName)

		case err.Error() == "http: request body too large":
			return fmt.Errorf("body must not be larger than %d bytes", maxBytes)

		// InvalidUnmarshalError = on a passe un mauvais type a Decode (ex: non-pointeur).
		// C'est un BUG dans NOTRE code, pas une erreur client → panic acceptable.
		case errors.As(err, &invalidUnmarshalError):
			panic(err)

		default:
			return err
		}
	}

	// Deuxieme Decode sur un struct vide pour verifier qu'il n'y a PAS de JSON
	// supplementaire dans le body. Si le body contient un seul JSON valide,
	// ce deuxieme Decode retourne io.EOF. Sinon = body malveillant.
	err = dec.Decode(&struct{}{})
	if err != io.EOF {
		return errors.New("body must only contain a single JSON value")
	}

	return nil
}

func (app *application) readString(qs url.Values, key string, defaultValue string) string {
	s := qs.Get(key)
	if s == "" {
		return defaultValue
	}
	return s
}

func (app *application) readCSV(qs url.Values, key string, defaultValue []string) []string {
	csv := qs.Get(key)
	if csv == "" {
		return defaultValue
	}
	return strings.Split(csv, ",")
}

func (app *application) readInt(qs url.Values, key string, defaultValue int, v *validator.Validator) int {
	s := qs.Get(key)
	if s == "" {
		return defaultValue
	}

	i, err := strconv.Atoi(s)
	if err != nil {
		v.AddError(key, "must be an integer value")
		return defaultValue
	}

	return i
}

// background lance une goroutine TRACKEE par le WaitGroup.
// Sans WaitGroup, le programme pourrait s'arreter (graceful shutdown) alors que
// des goroutines sont encore en cours (ex: envoi d'email).
//
// Pattern : wg.Add(1) AVANT le go func() pour eviter une race condition.
// Si on mettait Add(1) dans la goroutine, le main pourrait appeler wg.Wait()
// avant que la goroutine ait eu le temps de faire Add(1).
func (app *application) background(fn func()) {
	app.wg.Add(1)

	go func() {
		// defer wg.Done() decremente le compteur MEME si fn() panique.
		defer app.wg.Done()

		// defer recover() capture les panics dans la goroutine.
		// IMPORTANT : un panic dans une goroutine crashe TOUT le programme
		// (contrairement aux exceptions dans un thread en Java/Python).
		// recover() est la seule facon d'empecher ca.
		defer func() {
			if err := recover(); err != nil {
				app.logger.PrintError(fmt.Errorf("%s", err), nil)
			}
		}()

		fn()
	}()
}
