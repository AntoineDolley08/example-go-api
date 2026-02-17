// =============================================================================
// [14/21] MODELE UTILISATEURS — Acces base de donnees pour les users
// Appele par : handlers users [cmd/api/users.go], authenticate middleware [cmd/api/middleware.go]
// Appelle : PostgreSQL, golang.org/x/crypto/bcrypt, internal/validator
// =============================================================================
// Gere les utilisateurs avec hashage bcrypt des mots de passe et optimistic locking.
// Le type password utilise un pointeur *string pour distinguer "non fourni" vs "vide".

package data

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"time"

	"example-api-go.antoinedolley/internal/validator"
	"golang.org/x/crypto/bcrypt"
)

var (
	ErrDuplicateEmail = errors.New("duplicate email")
)

// Variable sentinelle : un User vide utilise comme marqueur pour "pas d'utilisateur".
// Comparaison par IDENTITE DE POINTEUR (u == AnonymousUser) et non par valeur.
// Pattern Go pour eviter les nil checks partout : au lieu de passer nil quand
// il n'y a pas d'utilisateur, on passe AnonymousUser.
var AnonymousUser = &User{}

// json:"-" sur Password et Version : ces champs ne seront JAMAIS envoyes en JSON.
// Meme en cas d'erreur de code, le hash du mot de passe ne fuira pas dans une reponse.
type User struct {
	ID        int64     `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	Password  password  `json:"-"`
	Activated bool      `json:"activated"`
	Version   int       `json:"-"`
}

// Comparaison par identite de pointeur : u et AnonymousUser pointent-ils
// vers la meme adresse memoire ? C'est plus fiable que comparer les champs.
func (u *User) IsAnonymous() bool {
	return u == AnonymousUser
}

// plaintext est un POINTEUR *string pour distinguer 3 etats :
//   - nil = pas de mot de passe fourni (ex: update sans changement de password)
//   - &"" = string vide fournie (erreur de validation)
//   - &"abc" = mot de passe fourni
// Avec un string normal, impossible de distinguer "non fourni" vs "vide" (les deux = "").
// C'est le pattern Go pour les valeurs optionnelles (equivalent de Option/Maybe/null).
type password struct {
	plaintext *string
	hash      []byte
}

// BCRYPT vs SHA pour les mots de passe :
// bcrypt est LENT PAR DESIGN (ici cost=12, soit 2^12 iterations ≈ 0.3 secondes).
// Cette lenteur rend le brute force impraticable (des millions d'annees pour tester
// toutes les combinaisons). SHA256 est RAPIDE (concu pour la performance), donc
// vulnerable aux attaques par dictionnaire.
// bcrypt inclut aussi un SALT aleatoire automatiquement dans le hash.
func (p *password) Set(plaintextPassword string) error {
	hash, err := bcrypt.GenerateFromPassword([]byte(plaintextPassword), 12)
	if err != nil {
		return err
	}
	// On stocke le plaintext temporairement pour la validation (longueur, etc.)
	// mais il ne sera JAMAIS persiste en DB — seul le hash est sauvegarde.
	p.plaintext = &plaintextPassword
	p.hash = hash
	return nil
}

// CompareHashAndPassword utilise une comparaison en TEMPS CONSTANT :
// le temps d'execution est le meme que le password soit correct ou non.
// Protection contre les timing attacks (deviner le password en mesurant le temps).
func (p *password) Matches(plaintextPassword string) (bool, error) {
	err := bcrypt.CompareHashAndPassword(p.hash, []byte(plaintextPassword))
	if err != nil {
		switch {
		case errors.Is(err, bcrypt.ErrMismatchedHashAndPassword):
			return false, nil
		default:
			return false, err
		}
	}
	return true, nil
}

func ValidateEmail(v *validator.Validator, email string) {
	v.Check(email != "", "email", "must be provided")
	v.Check(validator.Matches(email, validator.EmailRX), "email", "must be a valid email address")
}

func ValidatePasswordPlaintext(v *validator.Validator, password string) {
	v.Check(password != "", "password", "must be provided")
	v.Check(len(password) >= 8, "password", "must be at least 8 bytes long")
	// 72 bytes = limite bcrypt. Au-dela, bcrypt tronque silencieusement.
	v.Check(len(password) <= 72, "password", "must not be more than 72 bytes long")
}

func ValidateUser(v *validator.Validator, user *User) {
	v.Check(user.Name != "", "name", "must be provided")
	v.Check(len(user.Name) <= 500, "name", "must not be more than 500 bytes long")

	ValidateEmail(v, user.Email)

	// Validation conditionnelle grace au pointeur *string :
	// Si plaintext est nil, le password n'a pas ete fourni (ex: activation d'un user
	// existant). On skip la validation car on ne change pas le password.
	if user.Password.plaintext != nil {
		ValidatePasswordPlaintext(v, *user.Password.plaintext)
	}

	// panic() vs error : ici on utilise panic car un hash nil est un BUG dans notre
	// code (on a oublie d'appeler Set() avant Insert). Ce n'est PAS une erreur client.
	// En Go : panic = erreur de logique interne, error = probleme attendu.
	// Le middleware recoverPanic captera ce panic et retournera un 500 proprement.
	if user.Password.hash == nil {
		panic("missing password hash for user")
	}
}

type UserModel struct {
	DB *sql.DB
}

func (m UserModel) Insert(user *User) error {
	query := `
INSERT INTO users (name, email, password_hash, activated)
VALUES ($1, $2, $3, $4)
RETURNING id, created_at, version`

	args := []interface{}{user.Name, user.Email, user.Password.hash, user.Activated}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	err := m.DB.QueryRowContext(ctx, query, args...).Scan(&user.ID, &user.CreatedAt, &user.Version)
	if err != nil {
		switch {
		// Detection de violation de contrainte UNIQUE sur l'email.
		// On compare le message d'erreur car le driver pq n'expose pas les erreurs
		// PostgreSQL de facon typee. On convertit en erreur metier ErrDuplicateEmail.
		case err.Error() == `pq: duplicate key value violates unique constraint "users_email_key"`:
			return ErrDuplicateEmail
		default:
			return err
		}
	}

	return nil
}

func (m UserModel) GetByEmail(email string) (*User, error) {
	query := `
SELECT id, created_at, name, email, password_hash, activated, version
FROM users
WHERE email = $1`

	var user User

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	err := m.DB.QueryRowContext(ctx, query, email).Scan(
		&user.ID,
		&user.CreatedAt,
		&user.Name,
		&user.Email,
		// On scanne directement dans les champs prives du struct password.
		// Possible car on est dans le meme package (data).
		&user.Password.hash,
		&user.Activated,
		&user.Version,
	)

	if err != nil {
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return nil, ErrRecordNotFound
		default:
			return nil, err
		}
	}

	return &user, nil
}

// Update utilise le meme pattern d'optimistic locking que MovieModel.Update().
func (m UserModel) Update(user *User) error {
	query := `
UPDATE users
SET name = $1, email = $2, password_hash = $3, activated = $4, version = version + 1
WHERE id = $5 AND version = $6
RETURNING version`

	args := []interface{}{
		user.Name,
		user.Email,
		user.Password.hash,
		user.Activated,
		user.ID,
		user.Version,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	err := m.DB.QueryRowContext(ctx, query, args...).Scan(&user.Version)
	if err != nil {
		switch {
		case err.Error() == `pq: duplicate key value violates unique constraint "users_email_key"`:
			return ErrDuplicateEmail
		case errors.Is(err, sql.ErrNoRows):
			return ErrEditConflict
		default:
			return err
		}
	}

	return nil
}

// GetForToken retrouve un utilisateur a partir d'un token en clair.
// Le token envoye par le client est hashe puis compare au hash stocke en DB.
func (m UserModel) GetForToken(tokenScope, tokenPlaintext string) (*User, error) {
	// sha256.Sum256() retourne un ARRAY [32]byte (taille fixe, connue a la compilation).
	// Les arrays Go sont des types VALEUR (copies a l'assignation), contrairement
	// aux slices qui sont des references. C'est une distinction importante en Go.
	tokenHash := sha256.Sum256([]byte(tokenPlaintext))

	query := `
SELECT users.id, users.created_at, users.name, users.email, users.password_hash, users.activated, users.version
FROM users
INNER JOIN tokens
ON users.id = tokens.user_id
WHERE tokens.hash = $1
AND tokens.scope = $2
AND tokens.expiry > $3`

	// tokenHash[:] convertit l'array [32]byte en slice []byte.
	// Necessaire car le driver pq n'accepte pas les arrays, seulement les slices.
	// [:] cree une slice qui REFERENCE le meme memoire que l'array (pas de copie).
	args := []interface{}{tokenHash[:], tokenScope, time.Now()}

	var user User

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	err := m.DB.QueryRowContext(ctx, query, args...).Scan(
		&user.ID,
		&user.CreatedAt,
		&user.Name,
		&user.Email,
		&user.Password.hash,
		&user.Activated,
		&user.Version,
	)

	if err != nil {
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return nil, ErrRecordNotFound
		default:
			return nil, err
		}
	}

	return &user, nil
}

func (m UserModel) Get(id int64) (*User, error) {
	query := `
SELECT id, created_at, name, email, password_hash, activated, version
FROM users
WHERE id = $1`

	var user User

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	err := m.DB.QueryRowContext(ctx, query, id).Scan(
		&user.ID,
		&user.CreatedAt,
		&user.Name,
		&user.Email,
		&user.Password.hash,
		&user.Activated,
		&user.Version,
	)

	if err != nil {
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return nil, ErrRecordNotFound
		default:
			return nil, err
		}
	}

	return &user, nil
}
