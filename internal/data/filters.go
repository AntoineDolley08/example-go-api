// =============================================================================
// [17/21] FILTRES ET PAGINATION — Tri securise et metadonnees de pagination
// Appele par : listMoviesHandler [cmd/api/movies.go] via MovieModel.GetAll()
// =============================================================================
// Fournit la pagination (page, page_size), le tri securise (safelist),
// et les metadonnees de reponse (total records, last page, etc.).

package data

import (
	"math"
	"strings"

	"example-api-go.antoinedolley/internal/validator"
)

// Filters est reutilise par tous les handlers qui listent des ressources.
// SortSafelist est une WHITELIST de colonnes autorisees pour le tri.
type Filters struct {
	Page         int
	PageSize     int
	Sort         string
	SortSafelist []string
}

// Methodes en minuscule (limit, offset) = PRIVEES au package.
// En Go, la visibilite est determinee par la casse du premier caractere :
// majuscule = public (exporte), minuscule = prive (package seulement).
// Pas de keyword public/private/protected comme en Java ou C++.
func (f Filters) limit() int {
	return f.PageSize
}

func (f Filters) offset() int {
	return (f.Page - 1) * f.PageSize
}

// SAFELIST pour prevenir l'INJECTION SQL dans ORDER BY.
// Les requetes parametrees ($1, $2) ne supportent PAS les noms de colonnes
// dynamiques dans ORDER BY — on doit injecter la valeur dans le string SQL.
// La safelist garantit que seules des valeurs pre-approuvees sont acceptees.
// Si la valeur n'est pas dans la safelist → panic : c'est un bug du developpeur
// (la validation dans le handler aurait du rejeter la valeur avant).
func (f Filters) sortColumn() string {
	for _, safeValue := range f.SortSafelist {
		if f.Sort == safeValue {
			return strings.TrimPrefix(f.Sort, "-")
		}
	}

	// panic() et non return error : si on arrive ici, c'est une erreur de logique
	// interne (ValidateFilters aurait du filtrer avant). Le middleware recoverPanic
	// captera ce panic et retournera un 500 propre au client.
	panic("unsafe sort parameter: " + f.Sort)
}

func (f Filters) sortDirection() string {
	if strings.HasPrefix(f.Sort, "-") {
		return "DESC"
	}
	return "ASC"
}

func ValidateFilters(v *validator.Validator, f Filters) {
	v.Check(f.Page > 0, "page", "must be greater than zero")
	v.Check(f.Page <= 10_000_000, "page", "must be a maximum of 10 million")
	v.Check(f.PageSize > 0, "page_size", "must be greater than zero")
	v.Check(f.PageSize <= 100, "page_size", "must be a maximum of 100")
	// f.SortSafelist... decompose la slice en arguments variadic pour In().
	v.Check(validator.In(f.Sort, f.SortSafelist...), "sort", "invalid sort value")
}

// Metadata est inclus dans les reponses de liste pour la PAGINATION.
// omitempty sur tous les champs : si totalRecords == 0, on retourne un objet vide
// plutot qu'un objet avec plein de zeros.
type Metadata struct {
	CurrentPage  int `json:"current_page,omitempty"`
	PageSize     int `json:"page_size,omitempty"`
	FirstPage    int `json:"first_page,omitempty"`
	LastPage     int `json:"last_page,omitempty"`
	TotalRecords int `json:"total_records,omitempty"`
}

func calculateMetadata(totalRecords, page, pageSize int) Metadata {
	if totalRecords == 0 {
		return Metadata{}
	}

	return Metadata{
		CurrentPage:  page,
		PageSize:     pageSize,
		FirstPage:    1,
		// math.Ceil arrondit vers le haut : 12 records / 5 par page = 2.4 → 3 pages.
		// Conversion float64 obligatoire car Ceil travaille avec des floats.
		LastPage:     int(math.Ceil(float64(totalRecords) / float64(pageSize))),
		TotalRecords: totalRecords,
	}
}
