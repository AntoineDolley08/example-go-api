// =============================================================================
// [20/21] LOGGER JSON — Logging structure avec niveaux de severite
// Appele par : toute l'application via app.logger (initialise dans main.go)
// =============================================================================
// Logger thread-safe (sync.Mutex) qui ecrit des logs au format JSON structure.
// Satisfait l'interface io.Writer pour etre utilise par http.Server.ErrorLog.

package jsonlog

import (
	"encoding/json"
	"io"
	"os"
	"runtime/debug"
	"sync"
	"time"
)

// Type personnalise sur int8 : permet d'attacher des methodes (comme String())
// et apporte du type safety — on ne peut pas passer un int8 la ou Level est attendu.
type Level int8

// iota est un compteur auto-incremente dans un bloc const.
// LevelInfo = 0, LevelError = 1, LevelFatal = 2, LevelOff = 3.
// iota reset a 0 a chaque nouveau bloc const.
// C'est l'equivalent Go des enums dans d'autres langages.
const (
	LevelInfo  Level = iota
	LevelError
	LevelFatal
	LevelOff
)

// En implementant String(), Level satisfait implicitement l'interface fmt.Stringer.
// fmt.Println(LevelInfo) affichera "INFO" au lieu de "0".
func (l Level) String() string {
	switch l {
	case LevelInfo:
		return "INFO"
	case LevelError:
		return "ERROR"
	case LevelFatal:
		return "FATAL"
	default:
		return ""
	}
}

// sync.Mutex protege l'ecriture concurrente sur out (io.Writer).
// En Go, les goroutines s'executent en parallele et plusieurs peuvent
// logger simultanement. Sans mutex, les logs s'entremelenraient :
// {"level":"IN{"level":"ERROR"...FO"...} → illisible.
//
// ZERO VALUE de sync.Mutex : pas besoin d'initialisation.
// La valeur zero d'un Mutex est deverrouille et pret a l'emploi.
// C'est pourquoi New() n'initialise pas mu — la zero value suffit.
type Logger struct {
	out      io.Writer
	minLevel Level
	mu       sync.Mutex
}

// Retourne un POINTEUR *Logger car le struct sera modifie (mu.Lock/Unlock).
func New(out io.Writer, minLevel Level) *Logger {
	return &Logger{
		out:      out,
		minLevel: minLevel,
	}
}

func (l *Logger) PrintInfo(message string, properties map[string]string) {
	l.print(LevelInfo, message, properties)
}

func (l *Logger) PrintError(err error, properties map[string]string) {
	l.print(LevelError, err.Error(), properties)
}

func (l *Logger) PrintFatal(err error, properties map[string]string) {
	l.print(LevelFatal, err.Error(), properties)
	os.Exit(1)
}

// Methode privee (minuscule) : utilisable seulement dans ce package.
func (l *Logger) print(level Level, message string, properties map[string]string) (int, error) {
	// Optimisation : on quitte tot si le niveau est trop bas.
	// Evite le travail de serialisation JSON inutile.
	if level < l.minLevel {
		return 0, nil
	}

	// STRUCT ANONYME : on declare et initialise un struct en meme temps.
	// Utile quand le struct n'est utilise qu'a un seul endroit —
	// pas besoin de lui donner un nom ni de le definir au niveau du package.
	aux := struct {
		Level      string            `json:"level"`
		Time       string            `json:"time"`
		Message    string            `json:"message"`
		Properties map[string]string `json:"properties,omitempty"`
		Trace      string            `json:"trace,omitempty"`
	}{
		Level:      level.String(),
		Time:       time.Now().UTC().Format(time.RFC3339),
		Message:    message,
		Properties: properties,
	}

	// debug.Stack() retourne la stack trace complete (utile pour debugger).
	if level >= LevelError {
		aux.Trace = string(debug.Stack())
	}

	var line []byte

	line, err := json.Marshal(aux)
	if err != nil {
		line = []byte(LevelError.String() + ": unable to marshal log message:" + err.Error())
	}

	// mu.Lock() acquiert le mutex : si une autre goroutine l'a deja, on ATTEND.
	// defer mu.Unlock() garantit la liberation MEME en cas de panic.
	// Pattern classique : Lock() puis defer Unlock() immediatement apres.
	l.mu.Lock()
	defer l.mu.Unlock()

	return l.out.Write(append(line, '\n'))
}

// En implementant Write([]byte) (int, error), Logger satisfait l'interface io.Writer.
// Cela permet de passer notre Logger partout ou io.Writer est attendu.
// Utilise par http.Server.ErrorLog qui attend un *log.Logger (dont output = io.Writer).
// Toute ecriture sur le logger via cette interface sera logguee au niveau ERROR.
func (l *Logger) Write(message []byte) (n int, err error) {
	return l.print(LevelError, string(message), nil)
}
