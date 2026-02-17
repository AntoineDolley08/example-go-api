// =============================================================================
// [1/21] POINT D'ENTREE — Commencez la lecture ici
// Appelle : openDB(), data.NewModels() [internal/data/models.go], app.serve() [server.go]
// =============================================================================
// Bootstrap de l'application : parsing de la config CLI, connexion DB,
// initialisation des dependances, puis lancement du serveur HTTP.
//
// FLUX DE DEMARRAGE :
//   main() → flag.Parse()        — lire la config depuis les arguments CLI
//          → openDB(cfg)         — creer le connection pool PostgreSQL
//          → data.NewModels(db)  — initialiser tous les modeles [→ voir models.go]
//          → mailer.New(...)     — configurer le client SMTP [→ voir mailer.go]
//          → app.serve()         — demarrer le serveur HTTP [→ voir server.go]

package main

import (
	"context"
	"database/sql"
	"expvar"
	"flag"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"example-api-go.antoinedolley/internal/data"
	"example-api-go.antoinedolley/internal/jsonlog"
	"example-api-go.antoinedolley/internal/mailer"

	// BLANK IMPORT avec _ : on importe le package UNIQUEMENT pour ses EFFETS DE BORD.
	// Le driver pq s'enregistre aupres de database/sql dans sa fonction init() :
	//   func init() { sql.Register("postgres", &Driver{}) }
	// On n'utilise jamais pq directement dans notre code — tout passe par database/sql.
	// C'est le pattern standard Go pour les drivers de base de donnees.
	_ "github.com/lib/pq"
)

// var (et non const) car ces valeurs sont INJECTEES AU BUILD via le linker :
//   go build -ldflags "-X main.version=v1.0.0 -X main.buildTime=2024-01-01"
// const serait fige a la compilation, var permet la modification au link-time.
var (
	buildTime string
	version   string
)

// Configuration centralisee avec des STRUCTS IMBRIQUES.
// Toute la config est regroupee en un seul endroit (au lieu de variables globales).
// Les structs anonymes imbriques (db struct{...}) evitent de creer des types
// nommes qui ne seraient utilises qu'ici.
type config struct {
	port int
	env  string
	db   struct {
		dsn          string
		maxOpenConns int
		maxIdleConns int
		maxIdleTime  string
	}
	limiter struct {
		enabled bool
		rps     float64
		burst   int
	}
	smtp struct {
		host     string
		port     int
		username string
		password string
		sender   string
	}
	cors struct {
		trustedOrigins []string
	}
	jwt struct {
		secret string
	}
}

// INJECTION DE DEPENDANCES a la Go : toutes les dependances sont regroupees
// dans un struct "application". Les handlers y accedent via le receiver (app *application).
// Evite les variables globales et facilite le testing (on peut remplacer par des mocks).
//
// sync.WaitGroup a une ZERO VALUE utilisable : pas besoin d'initialisation.
// La zero value a un compteur de 0, pret a l'emploi. C'est typique en Go :
// beaucoup de types sont fonctionnels sans appel a New() ou make().
type application struct {
	config config
	logger *jsonlog.Logger
	models data.Models
	mailer mailer.Mailer
	wg     sync.WaitGroup
}

func main() {
	var cfg config

	// flag parse les arguments CLI : ./api -port=8080 -env=production
	// flag.IntVar(&cfg.port, ...) ecrit directement dans le champ du struct via pointeur.
	// Le 3eme argument est la valeur par defaut si le flag n'est pas fourni.
	flag.IntVar(&cfg.port, "port", 4000, "API server port")
	flag.StringVar(&cfg.env, "env", "development", "Environment (development|staging|production)")
	flag.StringVar(&cfg.db.dsn, "db-dsn", "", "PostgreSQL DSN")
	flag.IntVar(&cfg.db.maxOpenConns, "db-max-open-conns", 25, "PostgreSQL max open connections")
	flag.IntVar(&cfg.db.maxIdleConns, "db-max-idle-conns", 25, "PostgreSQL max idle connections")
	flag.StringVar(&cfg.db.maxIdleTime, "db-max-idle-time", "15m", "PostgreSQL max connection idle time")
	flag.BoolVar(&cfg.limiter.enabled, "limiter-enabled", true, "Enable rate limiter")
	flag.Float64Var(&cfg.limiter.rps, "limiter-rps", 2, "Rate limiter maximum requests per second")
	flag.IntVar(&cfg.limiter.burst, "limiter-burst", 4, "Rate limiter maximum burst")
	flag.StringVar(&cfg.smtp.host, "smtp-host", "smtp.mailtrap.io", "SMTP host")
	flag.IntVar(&cfg.smtp.port, "smtp-port", 25, "SMTP port")
	flag.StringVar(&cfg.smtp.username, "smtp-username", "0abf276416b183", "SMTP username")
	flag.StringVar(&cfg.smtp.password, "smtp-password", "d8672aa2264bb5", "SMTP password")
	flag.StringVar(&cfg.smtp.sender, "smtp-sender", "Greenlight <no-reply@greenlight.alexedwards.net>", "SMTP sender")

	// flag.Func pour une logique de parsing personnalisee.
	// Ici on split la string sur les espaces pour obtenir une slice.
	flag.Func("cors-trusted-origins", "Trusted CORS origins (space separated)", func(val string) error {
		cfg.cors.trustedOrigins = strings.Fields(val)
		return nil
	})

	flag.StringVar(&cfg.jwt.secret, "jwt-secret", "", "JWT secret")

	displayVersion := flag.Bool("version", false, "Display version and exit")

	// flag.Parse() DOIT etre appele pour lire os.Args et remplir les variables.
	flag.Parse()

	if *displayVersion {
		fmt.Printf("Version:\t%s\n", version)
		fmt.Printf("Build time:\t%s\n", buildTime)
		os.Exit(0)
	}

	logger := jsonlog.New(os.Stdout, jsonlog.LevelInfo)

	db, err := openDB(cfg)
	if err != nil {
		logger.PrintFatal(err, nil)
	}
	// defer db.Close() garantit la fermeture du pool de connexions avant la fin du main.
	// defer s'execute TOUJOURS, meme si le programme crashe via logger.PrintFatal.
	defer db.Close()

	logger.PrintInfo("database connection pool established", nil)

	// EXPVAR expose des metriques runtime sur /debug/vars en JSON.
	// Utile pour le monitoring en production (Prometheus, Grafana, etc.).
	expvar.NewString("version").Set(version)

	// expvar.Func wrape une fonction qui est appelee a CHAQUE requete sur /debug/vars.
	// Les valeurs sont donc toujours a jour (pas un snapshot).
	expvar.Publish("goroutines", expvar.Func(func() interface{} {
		return runtime.NumGoroutine()
	}))

	// db.Stats() retourne les metriques du connection pool : connexions ouvertes,
	// en cours d'utilisation, idle, en attente, etc.
	expvar.Publish("database", expvar.Func(func() interface{} {
		return db.Stats()
	}))

	expvar.Publish("timestamp", expvar.Func(func() interface{} {
		return time.Now().Unix()
	}))

	app := &application{
		config: cfg,
		logger: logger,
		models: data.NewModels(db),
		mailer: mailer.New(cfg.smtp.host, cfg.smtp.port, cfg.smtp.username, cfg.smtp.password, cfg.smtp.sender),
	}

	err = app.serve()
	if err != nil {
		logger.PrintFatal(err, nil)
	}
}

// openDB retourne un *sql.DB qui est un CONNECTION POOL (pas une connexion unique).
// Le pool est thread-safe et gere automatiquement l'ouverture/fermeture des connexions.
// Toutes les goroutines de l'application partagent le meme pool.
func openDB(cfg config) (*sql.DB, error) {
	// sql.Open ne cree PAS de connexion — il configure le pool.
	// La premiere vraie connexion est etablie au premier PingContext ou query.
	db, err := sql.Open("postgres", cfg.db.dsn)
	if err != nil {
		return nil, err
	}

	// TUNING DU CONNECTION POOL :
	// MaxOpenConns : nombre max de connexions TOTALES (actives + idle).
	// Si atteint, les nouvelles requetes ATTENDENT qu'une connexion se libere.
	db.SetMaxOpenConns(cfg.db.maxOpenConns)

	// MaxIdleConns : nombre max de connexions gardees en RESERVE dans le pool.
	// Les connexions idle sont reutilisees immediatement (pas de temps d'ouverture).
	db.SetMaxIdleConns(cfg.db.maxIdleConns)

	// MaxIdleTime : duree max d'inactivite avant qu'une connexion idle soit FERMEE.
	// Evite de garder des connexions ouvertes inutilement (resources DB limitees).
	duration, err := time.ParseDuration(cfg.db.maxIdleTime)
	if err != nil {
		return nil, err
	}
	db.SetConnMaxIdleTime(duration)

	// PingContext verifie qu'une VRAIE connexion peut etre etablie.
	// Timeout de 5 secondes : si la DB ne repond pas, on echoue au demarrage
	// plutot qu'au premier appel utilisateur.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err = db.PingContext(ctx)
	if err != nil {
		return nil, err
	}

	return db, nil
}
