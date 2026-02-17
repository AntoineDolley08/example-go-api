// =============================================================================
// [16/21] MODELE PERMISSIONS — Gestion des droits d'acces
// Appele par : requirePermission middleware [cmd/api/middleware.go],
//              registerUserHandler [cmd/api/users.go]
// Appelle : PostgreSQL (relation many-to-many users ↔ permissions)
// =============================================================================
// Gere les permissions via une table de liaison users_permissions.
// Permissions est un type custom sur []string avec une methode Include().

package data

import (
	"context"
	"database/sql"
	"time"

	"github.com/lib/pq"
)

// Type personnalise base sur une SLICE : Permissions est un []string avec des methodes.
// Permet d'ajouter des comportements (Include) a un type de base.
// En Go, on peut attacher des methodes a n'importe quel type (pas seulement des structs).
type Permissions []string

func (p Permissions) Include(code string) bool {
	for i := range p {
		if code == p[i] {
			return true
		}
	}
	return false
}

type PermissionModel struct {
	DB *sql.DB
}

// Requete avec INNER JOIN sur 3 tables : permissions ← users_permissions → users.
// Relation MANY-TO-MANY : un user peut avoir plusieurs permissions,
// et une permission peut etre attribuee a plusieurs users.
// La table users_permissions est la TABLE DE LIAISON (junction table).
func (m PermissionModel) GetAllForUser(userID int64) (Permissions, error) {
	query := `
SELECT permissions.code
FROM permissions
INNER JOIN users_permissions ON users_permissions.permission_id = permissions.id
INNER JOIN users ON users_permissions.user_id = users.id
WHERE users.id = $1`

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	rows, err := m.DB.QueryContext(ctx, query, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var permissions Permissions

	for rows.Next() {
		var permission string
		err := rows.Scan(&permission)
		if err != nil {
			return nil, err
		}
		permissions = append(permissions, permission)
	}

	if err = rows.Err(); err != nil {
		return nil, err
	}

	return permissions, nil
}

// VARIADIC parameter codes ...string : permet d'ajouter plusieurs permissions en un appel.
// AddForUser(userID, "movies:read", "movies:write")
//
// ANY($2) est l'operateur PostgreSQL pour verifier si un element est dans un tableau.
// SELECT ... WHERE code = ANY(ARRAY['movies:read', 'movies:write'])
// retourne les lignes dont le code est dans le tableau.
func (m PermissionModel) AddForUser(userID int64, codes ...string) error {
	query := `
INSERT INTO users_permissions
SELECT $1, permissions.id FROM permissions WHERE permissions.code = ANY($2)`

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	_, err := m.DB.ExecContext(ctx, query, userID, pq.Array(codes))
	return err
}
