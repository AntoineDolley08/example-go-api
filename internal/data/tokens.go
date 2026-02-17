// =============================================================================
// [15/21] MODELE TOKENS — Generation et stockage de tokens securises
// Appele par : handlers tokens et users [cmd/api/tokens.go, cmd/api/users.go]
// Appelle : crypto/rand, crypto/sha256, encoding/base32
// =============================================================================
// Genere des tokens aleatoires (crypto/rand), les encode en base32 (lisible),
// et stocke leur hash SHA-256 en DB. Le client recoit le plaintext, la DB le hash.

package data

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base32"
	"time"

	"example-api-go.antoinedolley/internal/validator"
)

// Constantes utilisees comme ENUM (Go n'a pas de type enum natif).
// Definir des constantes evite les fautes de frappe ("activaton" vs "activation")
// et permet au compilateur de verifier les valeurs dans un switch.
const (
	ScopeActivation     = "activation"
	ScopeAuthentication = "authentication"
	ScopePasswordReset  = "password-reset"
)

// Seuls Plaintext et Expiry sont visibles en JSON (pour le client).
// Hash, UserID et Scope sont caches (json:"-") : le client n'a pas besoin
// de connaitre le hash, et le scope est implicite selon l'endpoint.
type Token struct {
	Plaintext string    `json:"token"`
	Hash      []byte    `json:"-"`
	UserID    int64     `json:"-"`
	Expiry    time.Time `json:"expiry"`
	Scope     string    `json:"-"`
}

func generateToken(userID int64, ttl time.Duration, scope string) (*Token, error) {
	token := &Token{
		UserID: userID,
		Expiry: time.Now().Add(ttl),
		Scope:  scope,
	}

	// make([]byte, 16) alloue une slice de 16 octets initialises a zero.
	// 16 bytes = 128 bits d'entropie, suffisant pour un token securise.
	randomBytes := make([]byte, 16)

	// crypto/rand vs math/rand : crypto/rand utilise le CSPRNG de l'OS
	// (Cryptographically Secure Pseudo-Random Number Generator).
	// math/rand est PREDICTIBLE (base sur un seed) et ne doit JAMAIS etre
	// utilise pour la securite. crypto/rand peut echouer si l'OS a un probleme
	// avec son generateur d'aleatoire (extremement rare).
	_, err := rand.Read(randomBytes)
	if err != nil {
		return nil, err
	}

	// base32 encode les bytes en caracteres A-Z et 2-7 uniquement.
	// Plus lisible que base64 car evite la confusion 0/O, 1/l/I.
	// Ideal pour les tokens envoyes par email.
	// WithPadding(NoPadding) supprime les "=" de remplissage a la fin.
	token.Plaintext = base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(randomBytes)

	// SHA-256 pour stocker le token en DB (et non bcrypt). Pourquoi ?
	// - Le token fait 128 bits d'aleatoire pur → impossible a brute-forcer
	// - bcrypt est concu pour les passwords HUMAINS (faible entropie)
	// - SHA-256 est rapide et suffisant ici car l'entropie est deja elevee
	// - Si la DB est compromise, l'attaquant ne peut pas retrouver les tokens
	//
	// sha256.Sum256() retourne un ARRAY [32]byte (pas une slice).
	// hash[:] convertit l'array en slice pour stockage en DB.
	hash := sha256.Sum256([]byte(token.Plaintext))
	token.Hash = hash[:]

	return token, nil
}

func ValidateTokenPlaintext(v *validator.Validator, tokenPlaintext string) {
	v.Check(tokenPlaintext != "", "token", "must be provided")
	v.Check(len(tokenPlaintext) == 26, "token", "must be 26 bytes long")
}

type TokenModel struct {
	DB *sql.DB
}

// New est un raccourci qui genere ET insere le token en une seule operation.
func (m TokenModel) New(userID int64, ttl time.Duration, scope string) (*Token, error) {
	token, err := generateToken(userID, ttl, scope)
	if err != nil {
		return nil, err
	}

	err = m.Insert(token)
	return token, err
}

func (m TokenModel) Insert(token *Token) error {
	query := `
INSERT INTO tokens (hash, user_id, expiry, scope)
VALUES ($1, $2, $3, $4)`

	args := []interface{}{token.Hash, token.UserID, token.Expiry, token.Scope}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	_, err := m.DB.ExecContext(ctx, query, args...)
	return err
}

// DeleteAllForUser supprime TOUS les tokens d'un scope pour un user.
// Appele apres activation ou reset password pour invalider les anciens tokens.
func (m TokenModel) DeleteAllForUser(scope string, userID int64) error {
	query := `
DELETE FROM tokens
WHERE scope = $1 AND user_id = $2`

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	_, err := m.DB.ExecContext(ctx, query, scope, userID)
	return err
}
