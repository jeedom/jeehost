package host

import (
	"context"
	"time"

	"github.com/jeedom/jeehost/internal/tasks"
)

func (c *Controller) ConfigureHostnameWork(request HostnameRequest) tasks.Work {
	return func(ctx context.Context, p *tasks.Progress) error {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		if err := p.Step("Configuration du nom d’hôte : " + request.Hostname); err != nil {
			return err
		}
		if err := c.ConfigureHostname(ctx, request); err != nil {
			return err
		}
		return p.Step("Nom d’hôte enregistré et appliqué : " + request.Hostname)
	}
}

func (c *Controller) SetupTimeWork(install func(context.Context, func(string) error) error) tasks.Work {
	return func(ctx context.Context, p *tasks.Progress) error {
		ctx, cancel := context.WithTimeout(ctx, 25*time.Minute)
		defer cancel()
		if err := install(ctx, p.Step); err != nil {
			return err
		}
		if err := p.Step("Activation de Chrony et désactivation des autres services de temps"); err != nil {
			return err
		}
		if err := c.SetupChrony(ctx); err != nil {
			return err
		}
		return p.Step("Chrony activé ; synchronisation automatique en cours")
	}
}

func (c *Controller) ConfigureTimeWork(request TimeRequest) tasks.Work {
	return func(ctx context.Context, p *tasks.Progress) error {
		ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		if err := p.Step("Configuration des serveurs NTP et du fuseau horaire"); err != nil {
			return err
		}
		if err := c.ConfigureTime(ctx, request); err != nil {
			return err
		}
		return p.Step("Configuration enregistrée ; synchronisation automatique activée")
	}
}

func (c *Controller) SyncTimeWork() tasks.Work {
	return func(ctx context.Context, p *tasks.Progress) error {
		ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		if err := p.Step("Synchronisation NTP demandée ; attente d’une réponse du serveur"); err != nil {
			return err
		}
		if err := c.SyncTime(ctx); err != nil {
			return err
		}
		return p.Step("Synchronisation NTP confirmée")
	}
}
