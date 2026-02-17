// =============================================================================
// [4/21] CONTEXTE REQUETE — Stockage de l'utilisateur authentifie
// Appele par : authenticate() [middleware.go]
// Utilise par : requireAuthenticatedUser(), requirePermission() [middleware.go],
//               et tous les handlers qui ont besoin de connaitre l'utilisateur courant
// =============================================================================
// Fournit deux helpers pour stocker/recuperer l'utilisateur dans le contexte
// de la requete HTTP. Le middleware authenticate() ecrit, les handlers lisent.

package main

import (
	"context"
	"net/http"

	"example-api-go.antoinedolley/internal/data"
)

// Type personnalise pour les cles de contexte. Pourquoi pas juste string ?
// Si on utilisait string("user") comme cle, un autre package qui fait aussi
// context.WithValue(ctx, string("user"), ...) craserait notre valeur.
// En creant un type DISTINCT contextKey, seul notre package peut creer cette cle.
// Meme si la valeur sous-jacente est "user", les types differents = cles differentes.
type contextKey string

const userContextKey = contextKey("user")

// context.WithValue cree un NOUVEAU contexte (les contextes sont immutables en Go).
// r.WithContext(ctx) cree une nouvelle requete avec ce nouveau contexte.
// Pattern middleware : on enrichit le contexte a chaque etape de la chaine.
func (app *application) contextSetUser(r *http.Request, user *data.User) *http.Request {
	ctx := context.WithValue(r.Context(), userContextKey, user)
	return r.WithContext(ctx)
}

// TYPE ASSERTION avec le pattern "comma-ok" :
// Value() retourne interface{}, on doit le convertir en *data.User.
// .(*data.User) fait la conversion — si le type ne correspond pas, ok = false.
// panic si !ok car c'est un BUG : le middleware authenticate aurait du placer
// un User dans le contexte avant que ce code soit appele.
func (app *application) contextGetUser(r *http.Request) *data.User {
	user, ok := r.Context().Value(userContextKey).(*data.User)
	if !ok {
		panic("missing user value in request context")
	}
	return user
}
