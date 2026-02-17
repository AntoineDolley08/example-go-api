// =============================================================================
// [21/21] MAILER — Envoi d'emails SMTP avec templates embarques
// Appele par : background jobs dans users.go et tokens.go [cmd/api/]
// =============================================================================
// Envoie des emails via SMTP en utilisant des templates HTML/text embarques
// dans le binaire via la directive //go:embed (pas de fichiers externes a deployer).

package mailer

import (
	"bytes"
	"embed"
	"html/template"
	"time"

	"github.com/go-mail/mail/v2"
)

// DIRECTIVE //go:embed : instruction au COMPILATEUR (pas au runtime).
// Le contenu du dossier "templates" est embarque DANS le binaire compile.
// Avantages :
// - Pas besoin de deployer les fichiers templates separement
// - Pas de risque "file not found" en production
// - Le binaire est autonome (single binary deployment)
//
// IMPORTANT : le commentaire //go:embed DOIT etre juste au-dessus de la variable.
// Ce n'est PAS un commentaire normal mais une DIRECTIVE DU COMPILATEUR.
//
//go:embed "templates"
var templateFS embed.FS

// embed.FS implemente l'interface fs.FS (filesystem en lecture seule, en memoire).
// On peut l'utiliser avec template.ParseFS(), http.FS(), etc.

type Mailer struct {
	dialer *mail.Dialer
	sender string
}

// Retourne Mailer par VALEUR (pas pointeur) car :
// - Mailer est petit (un pointeur + un string)
// - Il n'est pas modifie apres creation (immutable)
// - dialer est deja un pointeur, donc pas de copie couteuse
func New(host string, port int, username, password, sender string) Mailer {
	dialer := mail.NewDialer(host, port, username, password)
	dialer.Timeout = 5 * time.Second

	return Mailer{
		dialer: dialer,
		sender: sender,
	}
}

// Receiver VALEUR (m Mailer) car Send ne modifie pas Mailer.
// data interface{} permet de passer n'importe quel type de donnees au template
// (map, struct, etc.). Le template accede aux champs via {{.FieldName}}.
func (m Mailer) Send(recipient, templateFile string, data interface{}) error {
	// ParseFS lit le template depuis le filesystem EMBARQUE (pas le disque).
	// template.New("email") cree un template nomme, puis ParseFS ajoute les
	// sous-templates definis dans le fichier (subject, plainBody, htmlBody).
	tmpl, err := template.New("email").ParseFS(templateFS, "templates/"+templateFile)
	if err != nil {
		return err
	}

	// new(bytes.Buffer) cree un buffer en memoire qui implemente io.Writer.
	// ExecuteTemplate ecrit le resultat du template dans ce buffer.
	// Chaque template (subject, plainBody, htmlBody) est execute separement.
	subject := new(bytes.Buffer)
	err = tmpl.ExecuteTemplate(subject, "subject", data)
	if err != nil {
		return err
	}

	plainBody := new(bytes.Buffer)
	err = tmpl.ExecuteTemplate(plainBody, "plainBody", data)
	if err != nil {
		return err
	}

	htmlBody := new(bytes.Buffer)
	err = tmpl.ExecuteTemplate(htmlBody, "htmlBody", data)
	if err != nil {
		return err
	}

	msg := mail.NewMessage()
	msg.SetHeader("To", recipient)
	msg.SetHeader("From", m.sender)
	msg.SetHeader("Subject", subject.String())
	msg.SetBody("text/plain", plainBody.String())
	// AddAlternative APRES SetBody : le client mail choisira HTML si supporte,
	// sinon le plain text. C'est le standard MIME multipart/alternative.
	msg.AddAlternative("text/html", htmlBody.String())

	// DialAndSend ouvre une connexion SMTP, envoie le message, puis ferme.
	// En cas de timeout (5s configurees dans New), retourne "dial tcp: i/o timeout".
	err = m.dialer.DialAndSend(msg)
	if err != nil {
		return err
	}

	return nil
}
