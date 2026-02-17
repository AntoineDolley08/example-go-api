// =============================================================================
// [12/21] REGISTRE DES MODELES — Point d'entree de la couche donnees
// Appele par : main() [cmd/api/main.go] via data.NewModels(db)
// Utilise par : tous les handlers via app.models.Movies, app.models.Users, etc.
// =============================================================================
// Centralise tous les modeles et definit les erreurs sentinelles partagees.
// NewModels() initialise chaque modele avec le meme connection pool *sql.DB.

package data

import (
	"database/sql"
	"errors"
)

// Erreurs SENTINELLES : des erreurs definies comme variables globales avec errors.New().
// Elles servent de "constantes d'erreur" comparables avec errors.Is() dans tout le code.
// C'est le pattern Go standard pour les erreurs previsibles (≠ erreurs inattendues).
// Equivalent d'exceptions nommees dans d'autres langages (NotFoundError, ConflictError).
var (
	ErrRecordNotFound = errors.New("record not found")
	ErrEditConflict   = errors.New("edit conflict")
)

// Pattern MODEL REGISTRY : un struct qui centralise tous les modeles de donnees.
// Sert d'INJECTION DE DEPENDANCES — on cree Models une fois dans main() et on le
// passe a l'application. Evite les variables globales et facilite le testing
// (on peut remplacer par des mocks).
type Models struct {
	Movies      MovieModel
	Permissions PermissionModel
	Tokens      TokenModel
	Users       UserModel
}

// Constructeur qui initialise chaque modele avec le MEME *sql.DB.
// *sql.DB est un CONNECTION POOL (pas une seule connexion) : il est thread-safe
// et concu pour etre partage entre toutes les goroutines de l'application.
func NewModels(db *sql.DB) Models {
	return Models{
		Movies:      MovieModel{DB: db},
		Permissions: PermissionModel{DB: db},
		Tokens:      TokenModel{DB: db},
		Users:       UserModel{DB: db},
	}
}
