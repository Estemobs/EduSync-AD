// Package mailer sends SMTP mails; it is shared by the labels
// (M24) and, in time, the self-service portal (M27).
//
// The SMTP password is only encrypted in storage (AES-256-GCM,
// internal/crypto), never written in clear text. The file produced
// (`label_mail.json`) is **strictly compatible** with the Python version
// (src/edusync_ad/core/mailer.py): `password_token` key, same field names.
package mailer

import (
	"bytes"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"mime/multipart"
	"net"
	"net/smtp"
	"net/textproto"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/estemobs/EduSync-AD/internal/config"
	"github.com/estemobs/EduSync-AD/internal/crypto"
)

// NomFichier is the name of the SMTP configuration file (kept since M24,
// the labels UI uses it).
const NomFichier = "label_mail.json"

// NomFichierCle is the name of the local key file (secret.key).
const NomFichierCle = "secret.key"

// ErreurMail reports an SMTP configuration or sending failure (message already
// in French).
type ErreurMail struct{ Message string }

// Error implements error.
func (e *ErreurMail) Error() string { return e.Message }

func erreurMail(format string, args ...any) error {
	return &ErreurMail{Message: fmt.Sprintf(format, args...)}
}

// MailConfig is the SMTP configuration; the password is only encrypted in
// storage.
type MailConfig struct {
	Host     string  `json:"host"`
	Port     int     `json:"port"`
	Username string  `json:"username"`
	Password string  `json:"password,omitempty"`
	UseTLS   bool    `json:"use_tls"`
	UseSSL   bool    `json:"use_ssl"`
	FromAddr string  `json:"from_addr"`
	FromName string  `json:"from_name"`
	Timeout  float64 `json:"timeout"`
}

// ConfigMailDefaut returns an empty configuration (port 587, STARTTLS).
func ConfigMailDefaut() *MailConfig {
	return &MailConfig{Port: 587, UseTLS: true, FromName: "EduSync AD", Timeout: 20.0}
}

// Validate checks the configuration (messages in French, like Python).
func (c *MailConfig) Validate() []string {
	var erreurs []string
	if strings.TrimSpace(c.Host) == "" {
		erreurs = append(erreurs, "Serveur SMTP renseigné requis.")
	}
	if c.Port < 1 || c.Port > 65535 {
		erreurs = append(erreurs, "Port SMTP invalide (1-65535).")
	}
	if strings.TrimSpace(c.FromAddr) == "" {
		erreurs = append(erreurs, "Adresse d'expéditrice requise.")
	} else if !strings.Contains(c.FromAddr, "@") {
		erreurs = append(erreurs, fmt.Sprintf("Adresse d'expéditrice « %s » invalide.", c.FromAddr))
	}
	if c.UseSSL && c.UseTLS {
		erreurs = append(erreurs, "SSL implicite et STARTTLS sont exclusifs.")
	}
	return erreurs
}

// VersDictStocke serializes the configuration for the disk (password
// encrypted under the "password_token" key).
func (c *MailConfig) VersDictStocke(clePath string) (map[string]any, error) {
	data := map[string]any{
		"host":      c.Host,
		"port":      c.Port,
		"username":  c.Username,
		"use_tls":   c.UseTLS,
		"use_ssl":   c.UseSSL,
		"from_addr": c.FromAddr,
		"from_name": c.FromName,
		"timeout":   c.Timeout,
	}
	if c.Password != "" {
		cle, err := clePour(clePath)
		if err != nil {
			return nil, err
		}
		jeton, err := crypto.Encrypt(cle, c.Password)
		if err != nil {
			return nil, fmt.Errorf("mailer: chiffrement du mot de passe: %w", err)
		}
		data["password_token"] = jeton
	}
	return data, nil
}

// DepuisDictStocke rebuilds the configuration from the Python format.
func DepuisDictStocke(data map[string]any, clePath string) *MailConfig {
	cfg := ConfigMailDefaut()
	cfg.Host = chaine(data["host"], "")
	cfg.Port = entier(data["port"], 587)
	cfg.Username = chaine(data["username"], "")
	cfg.UseTLS = booleen(data["use_tls"], true)
	cfg.UseSSL = booleen(data["use_ssl"], false)
	cfg.FromAddr = chaine(data["from_addr"], "")
	cfg.FromName = chaine(data["from_name"], "EduSync AD")
	cfg.Timeout = nombre(data["timeout"], 20.0)
	if jeton := chaine(data["password_token"], ""); jeton != "" {
		cle, err := clePour(clePath)
		if err != nil {
			return cfg
		}
		if clair, err := crypto.Decrypt(cle, jeton); err == nil {
			cfg.Password = clair
		} else {
			cfg.Password = "" // encryption key lost: to be typed again
		}
	}
	return cfg
}

// CheminConfigParDefaut returns the default path of label_mail.json.
func CheminConfigParDefaut() string {
	dir, err := config.ConfigDir()
	if err != nil || dir == "" {
		return NomFichier
	}
	return filepath.Join(dir, NomFichier)
}

// CheminCleParDefaut returns the default path of the local key.
func CheminCleParDefaut() string {
	dir, err := config.ConfigDir()
	if err != nil || dir == "" {
		return NomFichierCle
	}
	return filepath.Join(dir, NomFichierCle)
}

func clePour(clePath string) ([]byte, error) {
	if clePath == "" {
		clePath = CheminCleParDefaut()
	}
	return crypto.LoadOrCreateKey(clePath)
}

// ChargerConfig reads the SMTP configuration (missing or unreadable file →
// empty configuration: never blocking).
func ChargerConfig(chemin, clePath string) *MailConfig {
	if chemin == "" {
		chemin = CheminConfigParDefaut()
	}
	data, err := os.ReadFile(chemin)
	if err != nil {
		return ConfigMailDefaut()
	}
	var brut any
	if err := json.Unmarshal(data, &brut); err != nil {
		return ConfigMailDefaut()
	}
	carte, ok := brut.(map[string]any)
	if !ok {
		return ConfigMailDefaut()
	}
	return DepuisDictStocke(carte, clePath)
}

// SauvegarderConfig writes the SMTP configuration after validation (password
// encrypted on disk).
func SauvegarderConfig(cfg *MailConfig, chemin, clePath string) (string, error) {
	if errs := cfg.Validate(); len(errs) > 0 {
		return "", erreurMail("Configuration SMTP invalide : %s", strings.Join(errs, "; "))
	}
	if chemin == "" {
		chemin = CheminConfigParDefaut()
	}
	dict, err := cfg.VersDictStocke(clePath)
	if err != nil {
		return "", err
	}
	if dir := filepath.Dir(chemin); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", fmt.Errorf("mailer: création du dossier %s: %w", dir, err)
		}
	}
	data, err := json.MarshalIndent(dict, "", "  ")
	if err != nil {
		return "", fmt.Errorf("mailer: encodage JSON: %w", err)
	}
	if err := os.WriteFile(chemin, data, 0o600); err != nil {
		return "", fmt.Errorf("mailer: écriture de %s: %w", chemin, err)
	}
	return chemin, nil
}

// Message is a mail ready to be sent.
type Message struct {
	Sujet          string
	De             string
	Vers           string
	Corps          string
	PieceJointeNom string
	PieceJointe    []byte
}

// ConstruireMessage builds the message (configuration and recipient
// checked). Returns an ErreurMail if the configuration is incomplete or if the
// recipient is not a valid address.
func ConstruireMessage(cfg *MailConfig, vers, sujet, corps, sujetDefaut string) (*Message, error) {
	if errs := cfg.Validate(); len(errs) > 0 {
		return nil, erreurMail("Configuration SMTP invalide : %s", strings.Join(errs, "; "))
	}
	vers = strings.TrimSpace(vers)
	if !strings.Contains(vers, "@") {
		return nil, erreurMail("Adresse du destinataire « %s » invalide.", vers)
	}
	titre := strings.TrimSpace(sujet)
	if titre == "" {
		titre = sujetDefaut
	}
	if titre == "" {
		titre = "Message EduSync AD"
	}
	return &Message{
		Sujet: titre,
		De:    fmt.Sprintf("%s <%s>", cfg.FromName, cfg.FromAddr),
		Vers:  vers,
		Corps: corps,
	}, nil
}

// Octets serializes the message in RFC 5322 (UTF-8, base64 attachment).
func (m *Message) Octets() ([]byte, error) {
	var corps bytes.Buffer
	entetes := textproto.MIMEHeader{}
	entetes.Set("From", m.De)
	entetes.Set("To", m.Vers)
	entetes.Set("Subject", encoderEntete(m.Sujet))

	if len(m.PieceJointe) == 0 {
		entetes.Set("MIME-Version", "1.0")
		entetes.Set("Content-Type", "text/plain; charset=\"utf-8\"")
		entetes.Set("Content-Transfer-Encoding", "base64")
		entetes.Set("Content-Disposition", "inline")
		if _, err := ecrireEntetes(&corps, entetes); err != nil {
			return nil, err
		}
		corps.WriteString("\r\n")
		corps.WriteString(encoderBase64Lignes([]byte(m.Corps)))
		return corps.Bytes(), nil
	}

	limite := fmt.Sprintf("edusync-%d", time.Now().UnixNano())
	entetes.Set("MIME-Version", "1.0")
	entetes.Set("Content-Type", "multipart/mixed; boundary=\""+limite+"\"")
	if _, err := ecrireEntetes(&corps, entetes); err != nil {
		return nil, err
	}
	corps.WriteString("\r\n")

	multi := multipart.NewWriter(&corps)
	if err := multi.SetBoundary(limite); err != nil {
		return nil, err
	}

	// Message body.
	teteCorps := textproto.MIMEHeader{}
	teteCorps.Set("Content-Type", "text/plain; charset=\"utf-8\"")
	teteCorps.Set("Content-Transfer-Encoding", "base64")
	teteCorps.Set("Content-Disposition", "inline")
	partieCorps, err := multi.CreatePart(teteCorps)
	if err != nil {
		return nil, err
	}
	if _, err := partieCorps.Write([]byte(encoderBase64Lignes([]byte(m.Corps)))); err != nil {
		return nil, err
	}

	// Attachment.
	tetePiece := textproto.MIMEHeader{}
	tetePiece.Set("Content-Type", "application/pdf")
	tetePiece.Set("Content-Transfer-Encoding", "base64")
	tetePiece.Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", m.PieceJointeNom))
	partiePiece, err := multi.CreatePart(tetePiece)
	if err != nil {
		return nil, err
	}
	if _, err := partiePiece.Write([]byte(encoderBase64Lignes(m.PieceJointe))); err != nil {
		return nil, err
	}
	if err := multi.Close(); err != nil {
		return nil, err
	}
	return corps.Bytes(), nil
}

// Envoyeur carries a message already built to the SMTP server.
// The default implementation uses net/smtp; the tests inject a fake one.
type Envoyeur interface {
	Envoyer(cfg *MailConfig, msg *Message) error
}

// Envoyer sends a message already built; returns an ErreurMail on failure.
func Envoyer(cfg *MailConfig, msg *Message, envoyeur Envoyeur) error {
	if envoyeur == nil {
		envoyeur = envoyeurSMTP{}
	}
	if err := envoyeur.Envoyer(cfg, msg); err != nil {
		var em *ErreurMail
		if errors.As(err, &em) {
			return err
		}
		return erreurMail("Envoi impossible : %v", err)
	}
	return nil
}

// EnvoyerMail sends a mail without an attachment; returns an ErreurMail on failure.
func EnvoyerMail(cfg *MailConfig, vers, sujet, corps, sujetDefaut string, envoyeur Envoyeur) error {
	msg, err := ConstruireMessage(cfg, vers, sujet, corps, sujetDefaut)
	if err != nil {
		return err
	}
	return Envoyer(cfg, msg, envoyeur)
}

// EnvoyerEtiquette sends the PDF label of a recipient; returns an
// ErreurMail on failure. The bytes must be a PDF.
func EnvoyerEtiquette(cfg *MailConfig, vers, sujet, corps string, donneesPDF []byte, nomFichier string, envoyeur Envoyeur) error {
	msg, err := ConstruireMessage(cfg, vers, sujet, corps, "Votre étiquette")
	if err != nil {
		return err
	}
	if !bytes.HasPrefix(donneesPDF, []byte("%PDF")) {
		return erreurMail("Le fichier à joindre n'est pas un PDF.")
	}
	if nomFichier == "" {
		nomFichier = "etiquette.pdf"
	}
	msg.PieceJointeNom = nomFichier
	msg.PieceJointe = donneesPDF
	return Envoyer(cfg, msg, envoyeur)
}

// EnvoyerEtiquetteFichier reads the PDF from the disk then sends it.
func EnvoyerEtiquetteFichier(cfg *MailConfig, vers, sujet, corps, cheminPDF, nomFichier string, envoyeur Envoyeur) error {
	donnees, err := os.ReadFile(cheminPDF)
	if err != nil {
		return erreurMail("Lecture de l'étiquette PDF impossible : %v", err)
	}
	if nomFichier == "" {
		nomFichier = filepath.Base(cheminPDF)
	}
	return EnvoyerEtiquette(cfg, vers, sujet, corps, donnees, nomFichier, envoyeur)
}

// envoyeurSMTP is the default implementation (net/smtp).
type envoyeurSMTP struct{}

func (envoyeurSMTP) Envoyer(cfg *MailConfig, msg *Message) error {
	donnees, err := msg.Octets()
	if err != nil {
		return erreurMail("Envoi impossible : %v", err)
	}
	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	timeout := time.Duration(cfg.Timeout * float64(time.Second))
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	dialer := &net.Dialer{Timeout: timeout}

	var conn net.Conn
	if cfg.UseSSL {
		conn, err = tlsDial(dialer, addr, cfg.Host)
	} else {
		conn, err = dialer.Dial("tcp", addr)
	}
	if err != nil {
		return erreurMail("Envoi impossible : %v", err)
	}
	client, err := smtp.NewClient(conn, cfg.Host)
	if err != nil {
		_ = conn.Close()
		return erreurMail("Envoi impossible : %v", err)
	}
	defer client.Close() //nolint:errcheck // fermeture best-effort

	if !cfg.UseSSL && cfg.UseTLS {
		if err := client.StartTLS(tlsConfig(cfg.Host)); err != nil {
			return erreurMail("Envoi impossible : %v", err)
		}
	}
	if cfg.Username != "" {
		auth := smtp.PlainAuth("", cfg.Username, cfg.Password, cfg.Host)
		if err := client.Auth(auth); err != nil {
			return erreurMail("Authentification SMTP refusée (%v).", err)
		}
	}
	if err := client.Mail(cfg.FromAddr); err != nil {
		return erreurMail("Envoi impossible : %v", err)
	}
	for _, dest := range strings.Split(msg.Vers, ",") {
		dest = strings.TrimSpace(dest)
		if dest == "" {
			continue
		}
		if err := client.Rcpt(dest); err != nil {
			return erreurMail("Destinataire refusé par le serveur SMTP.")
		}
	}
	w, err := client.Data()
	if err != nil {
		return erreurMail("Envoi impossible : %v", err)
	}
	if _, err := w.Write(donnees); err != nil {
		_ = w.Close()
		return erreurMail("Envoi impossible : %v", err)
	}
	if err := w.Close(); err != nil {
		return erreurMail("Envoi impossible : %v", err)
	}
	return nil
}

// ─── Utilitaires ─────────────────────────────────────────────────────────

// tlsConfig returns the TLS configuration used for SMTP.
func tlsConfig(serveur string) *tls.Config {
	return &tls.Config{ServerName: serveur, MinVersion: tls.VersionTLS12}
}

// tlsDial opens an implicit TLS connection (SMTP over SSL, port 465).
func tlsDial(dialer *net.Dialer, addr, serveur string) (net.Conn, error) {
	return tls.DialWithDialer(dialer, "tcp", addr, tlsConfig(serveur))
}

func ecrireEntetes(buf *bytes.Buffer, entetes textproto.MIMEHeader) (int, error) {
	ordre := []string{"From", "To", "Subject", "MIME-Version", "Content-Type", "Content-Transfer-Encoding", "Content-Disposition"}
	for _, cle := range ordre {
		for _, valeur := range entetes.Values(cle) {
			if _, err := fmt.Fprintf(buf, "%s: %s\r\n", cle, valeur); err != nil {
				return 0, err
			}
		}
	}
	return buf.Len(), nil
}

func encoderEntete(texte string) string {
	for _, r := range texte {
		if r > 127 {
			return mime.BEncoding.Encode("utf-8", texte)
		}
	}
	return texte
}

// encoderBase64Lignes encodes to base64 and splits into lines of 76 characters
// (RFC 2045 limit).
func encoderBase64Lignes(donnees []byte) string {
	encode := base64.StdEncoding.EncodeToString(donnees)
	var b strings.Builder
	for len(encode) > 76 {
		b.WriteString(encode[:76])
		b.WriteString("\r\n")
		encode = encode[76:]
	}
	b.WriteString(encode)
	return b.String()
}

func chaine(v any, defaut string) string {
	if s, ok := v.(string); ok {
		return s
	}
	return defaut
}

func entier(v any, defaut int) int {
	switch t := v.(type) {
	case float64:
		return int(t)
	case int:
		return t
	}
	return defaut
}

func nombre(v any, defaut float64) float64 {
	switch t := v.(type) {
	case float64:
		return t
	case int:
		return float64(t)
	}
	return defaut
}

func booleen(v any, defaut bool) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	return defaut
}
