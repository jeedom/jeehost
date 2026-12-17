package config

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/jeedom/jeehost/internal/atomicfile"
)

const DefaultPath = "/etc/jeehost/config.json"
const DefaultStateDir = "/var/lib/jeehost"
const DefaultRuntimeDir = "/run/jeehost"

type Web struct {
	Address string `json:"address"`
	Port    int    `json:"port"`
}

type TLS struct {
	Hostname    string `json:"hostname,omitempty"`
	Certificate string `json:"certificate,omitempty"`
	Key         string `json:"key,omitempty"`
}

type Config struct {
	SchemaVersion int `json:"schema_version"`
	Web           Web `json:"web"`
	API           Web `json:"api"`
	TLS           TLS `json:"tls"`
}

type Loaded struct {
	Config      Config
	Source      string
	Warnings    []string
	Observation bool
}

func Default() Config {
	return Config{SchemaVersion: 1, Web: Web{Address: "0.0.0.0", Port: 81}, API: Web{Address: "127.0.0.1", Port: 82}}
}
func (c Config) Address() string      { return net.JoinHostPort(c.Web.Address, strconv.Itoa(c.Web.Port)) }
func (c Config) APIAddress() string   { return net.JoinHostPort(c.API.Address, strconv.Itoa(c.API.Port)) }
func (c Config) HTTPSAddress() string { return c.Address() }
func (c Config) APIURL() string       { return "http://" + c.APIAddress() + "/api/v1" }

func (c Config) Validate() error {
	if c.SchemaVersion != 1 {
		return errors.New("version de configuration non prise en charge")
	}
	if _, err := netip.ParseAddr(c.Web.Address); err != nil {
		return errors.New("l'adresse d'écoute doit être une adresse IP")
	}
	if c.Web.Port < 1 || c.Web.Port > 65535 {
		return errors.New("le port doit être compris entre 1 et 65535")
	}

	if c.TLS.Hostname != "" {
		if len(c.TLS.Hostname) > 253 || strings.HasPrefix(c.TLS.Hostname, ".") || strings.HasSuffix(c.TLS.Hostname, ".") {
			return errors.New("nom DNS HTTPS invalide")
		}
		for _, label := range strings.Split(c.TLS.Hostname, ".") {
			if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
				return errors.New("nom DNS HTTPS invalide")
			}
			for _, r := range label {
				if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-') {
					return errors.New("nom DNS HTTPS invalide")
				}
			}
		}
	}
	if (c.TLS.Certificate == "") != (c.TLS.Key == "") {
		return errors.New("le certificat HTTPS et sa clé doivent être fournis ensemble")
	}
	if c.TLS.Certificate != "" && (!filepath.IsAbs(c.TLS.Certificate) || !filepath.IsAbs(c.TLS.Key)) {
		return errors.New("les chemins du certificat et de sa clé doivent être absolus")
	}
	ip, err := netip.ParseAddr(c.API.Address)
	if err != nil || !ip.IsLoopback() || c.API.Port < 1 || c.API.Port > 65535 || c.API.Port == 80 || c.API.Port == c.Web.Port {
		return errors.New("l'API nécessite une adresse de boucle locale et un port distinct de Jeehost et Jeedom")
	}
	return nil
}

func Read(path string) (Config, error) {
	var c Config
	if err := atomicfile.ReadJSON(path, &c); err != nil {
		return c, err
	}
	// Existing schema-1 configurations predate the machine API.
	if c.API == (Web{}) {
		c.API = Default().API
		if c.Web.Port == c.API.Port {
			c.API.Port++
		}
	}

	return c, c.Validate()
}

func Load(path string) Loaded {
	c, err := Read(path)
	if err == nil {
		return Loaded{Config: c, Source: "configuration"}
	}
	previous, previousErr := Read(path + ".last-good")
	if previousErr == nil {
		return Loaded{Config: previous, Source: "dernière configuration valide", Warnings: []string{fmt.Sprintf("Configuration indisponible ou invalide (%v). Repli sur la dernière configuration valide ; le fichier d'origine est conservé.", err)}}
	}
	if errors.Is(err, os.ErrNotExist) && errors.Is(previousErr, os.ErrNotExist) {
		return Loaded{Config: Default(), Source: "valeurs par défaut"}
	}
	c = Default()
	c.Web.Address = "127.0.0.1"
	return Loaded{Config: c, Source: "récupération locale", Observation: true, Warnings: []string{fmt.Sprintf("Aucune configuration valide (%v ; secours : %v). Observation seule, écoute locale ; corrigez %s puis redémarrez.", err, previousErr, path)}}
}

func Save(path string, c Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	return atomicfile.WriteJSON(path, c)
}

// Listen validates a changed port before accepting it as the last usable one.
// A bad edit is left intact for diagnosis and never stops another service.
func Listen(path string, loaded Loaded) (net.Listener, Loaded, error) {
	l, err := net.Listen("tcp", loaded.Config.Address())
	if err != nil {
		previous, e := Read(path + ".last-good")
		if e != nil || previous == loaded.Config {
			return nil, loaded, fmt.Errorf("écoute %s impossible : %w", loaded.Config.Address(), err)
		}
		l, e = net.Listen("tcp", previous.Address())
		if e != nil {
			return nil, loaded, fmt.Errorf("écoute demandée : %v ; écoute de secours : %w", err, e)
		}
		loaded.Warnings = append(loaded.Warnings, fmt.Sprintf("Écoute %s impossible (%v). Retour à %s ; configuration demandée conservée.", loaded.Config.Address(), err, previous.Address()))
		loaded.Config, loaded.Source = previous, "dernière écoute valide"
	}
	if !loaded.Observation {
		if err := Save(path+".last-good", loaded.Config); err != nil {
			loaded.Warnings = append(loaded.Warnings, "Impossible d'enregistrer la configuration de secours : "+err.Error())
			loaded.Observation = true
		}
	}
	return l, loaded, nil
}
