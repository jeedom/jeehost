package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jeedom/jeehost/internal/auth"
	"github.com/jeedom/jeehost/internal/buildinfo"
	"github.com/jeedom/jeehost/internal/cellular"
	"github.com/jeedom/jeehost/internal/config"
	"github.com/jeedom/jeehost/internal/deploy"
	"github.com/jeedom/jeehost/internal/eeprom"
	"github.com/jeedom/jeehost/internal/host"
	"github.com/jeedom/jeehost/internal/integration"
	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/logaccess"
	"github.com/jeedom/jeehost/internal/logs"
	"github.com/jeedom/jeehost/internal/luna"
	"github.com/jeedom/jeehost/internal/metrics"
	"github.com/jeedom/jeehost/internal/network"
	"github.com/jeedom/jeehost/internal/provision"
	"github.com/jeedom/jeehost/internal/service"
	"github.com/jeedom/jeehost/internal/sshkeys"
	"github.com/jeedom/jeehost/internal/tasks"
	"github.com/jeedom/jeehost/internal/update"
	"github.com/jeedom/jeehost/internal/web"
	"github.com/jeedom/jeehost/internal/webtls"
)

type Paths struct {
	Config     string
	StateDir   string
	RuntimeDir string
}

func DefaultPaths() Paths {
	return Paths{config.DefaultPath, config.DefaultStateDir, config.DefaultRuntimeDir}
}

func Run(ctx context.Context, paths Paths, logger *slog.Logger, journal *service.JournalPolicy) error {
	l, err := lock.Acquire(filepath.Join(paths.RuntimeDir, "service.lock"))
	if err != nil {
		return fmt.Errorf("une seule instance du service est autorisée : %w", err)
	}
	defer l.Close()
	var ring *luna.Ring
	if paths == DefaultPaths() {
		ring = luna.DetectRing()
		defer ring.Close()
		ring.Show(luna.JeehostStarting, logger)
	}
	loaded := config.Load(paths.Config)
	m := tasks.New(paths.StateDir, paths.RuntimeDir)
	feed := integration.NewSyncStore()
	logTask := networkTaskEvents(logger)
	m.OnEvent = func(event tasks.Event) {
		logTask(event)
		feed.Task(event)
	}
	if err := os.MkdirAll(paths.StateDir, 0700); err != nil {
		loaded.Observation = true
		loaded.Warnings = append(loaded.Warnings, "État persistant inaccessible : "+err.Error())
	}
	if err := m.Recover(); err != nil {
		loaded.Observation = true
		loaded.Warnings = append(loaded.Warnings, "Historique non réconcilié : "+err.Error())
	}
	// Validate TLS before accepting a configuration as last-good. An unreadable
	// user certificate must not overwrite the working recovery configuration.
	identity := auth.Identity()
	prepareTLS := func(c config.Config) (*webtls.Provider, error) {
		return webtls.Open(filepath.Join(paths.StateDir, "tls"), c.TLS.Certificate, c.TLS.Key, identity, c.TLS.Hostname)
	}
	requestedTLS := loaded.Config.TLS
	tlsProvider, err := prepareTLS(loaded.Config)
	if err != nil {
		return fmt.Errorf("initialisation HTTPS : %w", err)
	}
	listener, loaded, err := config.Listen(paths.Config, loaded)
	if err != nil {
		return err
	}
	defer listener.Close()
	if loaded.Config.TLS != requestedTLS {
		tlsProvider, err = prepareTLS(loaded.Config)
		if err != nil {
			return fmt.Errorf("initialisation HTTPS de secours : %w", err)
		}
	}

	if paths == DefaultPaths() {
		if err := auth.EnsurePolicy(); err != nil {
			return fmt.Errorf("configuration PAM : %w", err)
		}
	}
	sessions, err := auth.New(auth.PAM{}, filepath.Join(paths.StateDir, "web-sessions.json"), identity, auth.AccountStamp)
	if err != nil {
		return fmt.Errorf("sessions web : %w", err)
	}
	defer sessions.Close()
	apiListener, apiErr := net.Listen("tcp", loaded.Config.APIAddress())
	if apiErr != nil {
		loaded.Warnings = append(loaded.Warnings, "API locale indisponible : "+apiErr.Error())
	} else {
		defer apiListener.Close()
	}
	interval, err := service.WatchdogInterval()
	if err != nil {
		return err
	}
	for _, warning := range loaded.Warnings {
		logger.Warn(warning)
	}
	serviceCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var mu sync.RWMutex
	status := web.Status{Version: buildinfo.Version, Commit: buildinfo.Commit, StartedAt: time.Now().UTC(), Config: loaded.Config, ConfigSource: loaded.Source, Observation: loaded.Observation, Warnings: loaded.Warnings, Jeedom: "Supervision Docker/Jeedom active ; modes auto, manuel et maintenance"}
	var restartPending bool
	snapshot := func() web.Status {
		mu.RLock()
		defer mu.RUnlock()
		s := status
		s.Host.RebootRequired = s.Host.RebootRequired || restartPending
		return s
	}
	reason := ""
	if paths != DefaultPaths() {
		reason = "La mise à jour web nécessite l'installation standard du service."
	} else if err := service.CheckInstall(); err != nil {
		reason = err.Error()
	} else if _, err := os.Stat("/etc/systemd/system/jeehost.service"); err != nil {
		reason = "Installez d'abord le service Jeehost."
	} else if _, err := exec.LookPath("systemd-run"); err != nil {
		reason = "systemd-run est nécessaire pour la mise à jour web."
	}
	updates := update.NewWebController(m, reason)
	installationReason := reason
	if loaded.Config.Web.Port == 80 {
		installationReason = "Jeehost utilise le port 80 réservé à Jeedom ; configurez un autre port pour Jeehost."
	}
	installation := deploy.New(m, installationReason)
	installation.Diagnostic = func(reason string) {
		logger.Warn("Supervision Jeedom : intervention ou nouveau contrôle nécessaire", "subsystem", "jeedom", "reason", reason)
	}
	installation.APIURL = loaded.Config.APIURL()
	viewers := newViewers()
	installation.DiskSamplingInterval = viewers.diskInterval
	installation.DiskSamplingWake = viewers.wakeDisk
	go installation.RunDiskSampling(serviceCtx)
	go monitorUpdates(serviceCtx, installation.HostMaintainer(), func(alerts []string, restart bool, health provision.UnattendedStatus) {
		feed.Updates(health, restart)
		mu.Lock()
		status.Warnings = append(append([]string(nil), loaded.Warnings...), alerts...)
		restartPending = restart
		mu.Unlock()
	})
	if loaded.Observation {
		installation.Reason = "Observation seule : corrigez la configuration ou l'état persistant."
	}
	networkManager := network.New(m)
	networkManager.BeforeChange = networkManager.RequireSetup
	networkManager.CanResumeSetup = func() bool { return !loaded.Observation }
	cellularManager := cellular.New(m)
	cellularManager.PrimaryInternet = networkManager.PrimaryInternet
	cellularManager.PrimaryRoute = networkManager.PrimaryRoute
	cellularManager.InternetCheckEnabled = networkManager.InternetCheckEnabled
	networkManager.Diagnostic = func(reason string) {
		logger.Warn("Contrôle réseau à vérifier", "subsystem", "network", "reason", reason)
	}
	cellularManager.Diagnostic = func(phase, reason string) {
		logger.Warn("Secours 4G indisponible", "subsystem", "network", "phase", phase, "reason", reason)
	}
	cellularManager.Blocked = func() bool {
		if loaded.Observation || networkManager.SetupPending() {
			return true
		}
		pending, err := networkManager.PendingStatus()
		if err != nil || pending != nil {
			return true
		}
		u := updates.Status()
		return u.WorkerActive()
	}
	networkManager.Blocked = cellularManager.Blocked
	updates.Automatic.Ready = func() bool {
		if networkManager.SetupPending() {
			return false
		}
		s := snapshot()
		if s.Observation || !s.Installation.Enabled || s.Installation.Error != "" {
			return false
		}
		state := s.Installation.State
		return state == nil || state.Phase == "ready" && state.ImageChange == nil && state.HostChange == nil && state.Reset == nil
	}
	installation.ImageUpdatesReady = func() bool {
		s := snapshot()
		return !cellularManager.Blocked() && !s.Observation && s.Installation.Enabled && s.Host.Docker.State == "available"
	}
	hostController := host.NewController()
	var inputDone <-chan struct{}
	defer func() {
		cancel()
		if inputDone != nil {
			<-inputDone
		}
		m.Wait()
	}()
	var recovery *auth.Recovery
	var keys *sshkeys.Manager
	if paths == DefaultPaths() {
		button := luna.DefaultButton()
		cellularManager.IsLuna = button.IsLuna
		if button.DetectedLuna() {
			networkManager.IsLuna = button.DetectedLuna
		}
		var input *luna.Input
		available := button.Available
		if button.NativeBoard() {
			input = &luna.Input{}
			available = input.Available
		} else {
			if err := button.Ensure(); err != nil {
				logger.Warn("Intégration du bouton Luna indisponible", "error", err)
			}
			go button.Maintain(serviceCtx, func(err error) { logger.Warn("Intégration du bouton Luna indisponible", "error", err) })
		}
		recovery = auth.NewRecovery(sessions, available)
		recovery.Logger = logger
		if input != nil {
			recovery.OnWaiting = func(until time.Time) { ring.RecoveryWaiting(until, logger) }
			inputDone = input.Start(serviceCtx, luna.PowerGestures{
				ShortPress: recovery.PhysicalPress,
				Indicate:   func(state luna.RingState) { ring.Gesture(state, logger) },
				Power: func(action string) {
					if snapshot().Observation || updates.Status().WorkerActive() {
						logger.Warn("Action du bouton Luna indisponible en observation ou pendant la mise à jour", "action", action)
						return
					}
					if _, err := m.Start(serviceCtx, "host-"+action, m.PowerWork(action, hostController.Power)); err != nil {
						logger.Warn("Action du bouton Luna refusée", "action", action, "error", err)
					}
				},
			}, logger)
		}
		root, err := user.LookupId("0")
		if err == nil {
			keys = &sshkeys.Manager{Home: root.HomeDir, LockPath: filepath.Join(paths.RuntimeDir, "ssh-keys.lock")}
		}
	}
	metricStore := metrics.New(paths.StateDir)
	if err := metricStore.Prune(); err != nil {
		logger.Warn("Purge des métriques impossible", "error", err)
	}
	eepromManager := eeprom.New(m)
	hostMaintenanceBlocked := func() bool {
		if cellularManager.Blocked() {
			return true
		}
		state, err := deploy.LoadState(installation.StatePath)
		return !errors.Is(err, os.ErrNotExist) && (err != nil || state.Phase != "ready" || state.ImageChange != nil || state.HostChange != nil || state.Reset != nil)
	}
	eepromManager.Blocked = hostMaintenanceBlocked
	rebootScheduler := host.NewRebootScheduler(hostController, m)
	rebootScheduler.Blocked = hostMaintenanceBlocked
	logAccess := logaccess.New(logaccess.Catalog{Host: hostController, Installation: installation})
	installChrony := provision.DefaultMaintainer().EnsureChrony
	if paths != DefaultPaths() || os.Geteuid() != 0 {
		journal = nil
	}
	handler, err := web.New(web.Options{EEPROM: eepromManager, Metrics: metricStore, Auth: sessions, Recovery: recovery, SSHKeys: keys, TLS: tlsProvider, Context: serviceCtx, Snapshot: snapshot, ViewActivity: viewers.visit, Tasks: m, Updates: updates, Installation: installation, Network: networkManager, Cellular: cellularManager, Host: hostController, Reboot: rebootScheduler, Logs: logAccess, Journal: journal, InstallChrony: installChrony})
	if err != nil {
		return err
	}
	server := &http.Server{TLSConfig: tlsProvider.Config(), Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10}
	startupHostname, _ := os.Hostname()
	webListener := webtls.RedirectHTTP(listener, func(value string) bool {
		return web.AllowedHost(value, strings.ToLower(startupHostname), loaded.Config.TLS.Hostname)
	})
	defer webListener.Close()
	updateWriteAllowed := func() error {
		if u := updates.Status(); u.WorkerActive() {
			return lock.ErrBusy
		}
		return nil
	}
	apiOptions := integration.Options{
		Sync:    feed,
		Context: serviceCtx, Authenticate: installation.AuthenticateAPI, Tasks: m, Services: installation.Services, Updates: updates,
		Installation: installation, Logs: logAccess, Metrics: metricStore, ManagementActivity: viewers.visit, ManagementWebPort: loaded.Config.Web.Port,
		Settings: integration.SettingsOptions{
			Host: hostController, Reboot: rebootScheduler, Network: networkManager, Cellular: cellularManager,
			InstallChrony: installChrony, WriteAllowed: updateWriteAllowed, WebAddress: loaded.Config.Web.Address,
		},
		Snapshot: func() integration.Snapshot {
			s := snapshot()
			return integration.Snapshot{Version: s.Version, Commit: s.Commit, StartedAt: s.StartedAt, Observation: s.Observation, Host: s.Host, Jeedom: s.Installation, Services: s.Services, Docker: s.DockerServices}
		},
		WriteAllowed: func() error {
			if report := snapshot().Installation; !report.Enabled {
				return errors.New("Gestion des services indisponible : " + report.Reason)
			}
			return updateWriteAllowed()
		},
	}
	if journal != nil {
		apiOptions.Journal = journal
	}
	apiHandler := integration.New(apiOptions)
	apiServer := &http.Server{Handler: apiHandler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10}
	// A root-only local socket makes CLI status independent of web port edits.
	socketPath := filepath.Join(paths.RuntimeDir, "control.sock")
	if info, e := os.Lstat(socketPath); e == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return errors.New("le chemin control.sock existe et n'est pas un socket ; conservé")
		}
		if err := os.Remove(socketPath); err != nil {
			return err
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	}
	control, err := net.Listen("unix", socketPath)
	if err != nil {
		return err
	}
	defer control.Close()
	if err := os.Chmod(socketPath, 0600); err != nil {
		return err
	}
	controlServer := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 10 * time.Second, MaxHeaderBytes: 16 << 10}
	if recovery != nil {
		startupCtx, startupCancel := context.WithTimeout(serviceCtx, 20*time.Second)
		changed, err := sessions.RetireFactoryPassword(startupCtx, recovery.Enabled)
		startupCancel()
		if err != nil {
			logger.Warn("Remplacement du mot de passe usine Luna impossible", "error", err)
		} else if changed {
			logger.Info("Mot de passe usine Luna remplacé ; récupération par le bouton Alimentation")
		}
	}

	errorsCh := make(chan error, 3)
	var cellularDone chan struct{}
	go func() { errorsCh <- server.ServeTLS(webListener, "", "") }()
	go func() { errorsCh <- controlServer.Serve(control) }()
	if apiListener != nil {
		go func() { errorsCh <- apiServer.Serve(apiListener) }()
	}
	defer func() {
		cancel()
		_ = service.Notify("STOPPING=1")
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer stopCancel()
		_ = server.Shutdown(stopCtx)
		_ = controlServer.Shutdown(stopCtx)
		_ = apiServer.Shutdown(stopCtx)
		if cellularDone != nil {
			<-cellularDone
		}
	}()
	probeAddress := listener.Addr().(*net.TCPAddr)
	probeIP := probeAddress.IP
	if probeIP.IsUnspecified() {
		if probeIP.To4() != nil {
			probeIP = net.ParseIP("127.0.0.1")
		} else {
			probeIP = net.ParseIP("::1")
		}
	}
	probeURL := "https://" + net.JoinHostPort(probeIP.String(), fmt.Sprint(probeAddress.Port)) + "/api/v1/health"
	transport := &http.Transport{Proxy: nil, DisableKeepAlives: true, TLSClientConfig: tlsProvider.ProbeConfig()}
	defer transport.CloseIdleConnections()
	client := &http.Client{Timeout: 3 * time.Second, Transport: transport}
	probe := func(ctx context.Context) error {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, probeURL, nil)
		r, e := client.Do(req)
		if e != nil {
			return e
		}
		defer r.Body.Close()
		_, e = io.Copy(io.Discard, io.LimitReader(r.Body, 1024))
		if r.StatusCode != http.StatusOK {
			return fmt.Errorf("contrôle HTTP : %d", r.StatusCode)
		}
		return e
	}
	if err := networkManager.Recover(serviceCtx); err != nil && !errors.Is(err, lock.ErrBusy) {
		logger.Error("Retour réseau en attente", "error", err)
	}
	if err := installation.ResumeReset(serviceCtx); err != nil && !errors.Is(err, lock.ErrBusy) {
		logger.Error("Reprise du reset suspendue", "error", err)
	}
	// Only native Luna hardware needs the fast link and installation display.
	var ringTicks <-chan time.Time
	if ring != nil {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		ringTicks = ticker.C
	}
	baseRing := luna.JeehostStarting
	offline := false
	sampleLink := func() {
		ctx, cancel := context.WithTimeout(serviceCtx, time.Second)
		defer cancel()
		if online, err := networkManager.LocalUplink(ctx); err == nil {
			offline = !online
		}
	}
	if ring != nil {
		sampleLink()
	}
	var interrupted lunaDownloadWait
	refreshRing := func() {
		var install tasks.ImageInstallStatus
		if baseRing == luna.JeehostStarting {
			install = m.InstallImageStatus()
		}
		if state := interrupted.display(baseRing, offline, install); state != 0 {
			ring.Show(state, logger)
		} else {
			ring.ShowPull(install.Percent, logger)
		}
	}
	showRing := func(report deploy.Report) {
		if ring != nil {
			baseRing = lunaRingState(report)
			refreshRing()
		}
	}
	var schedule observationSchedule
	lastHistoryCleanup := time.Now()
	var hostInspector host.Inspector
	var networkReport network.Report
	observe := func(ctx context.Context, safetyCycle bool) error {
		plan := schedule.next(time.Now(), viewers.active(), safetyCycle)
		if err := metricStore.Prune(); err != nil {
			logger.Warn("Purge des métriques impossible", "error", err)
		}
		if time.Since(lastHistoryCleanup) >= time.Hour {
			if err := m.Prune(); !errors.Is(err, lock.ErrBusy) {
				lastHistoryCleanup = time.Now()
				if err != nil {
					logger.Warn("Purge de l’historique incomplète", "error", err)
				}
			}
		}
		if plan.supervision {
			// The controller publishes and deduplicates precondition failures itself.
			_ = installation.Tick(ctx)
		}
		if plan.networkRecovery {
			if err := networkManager.Recover(ctx); err != nil && !errors.Is(err, lock.ErrBusy) {
				logger.Error("Retour réseau en attente", "error", err)
			}
		}
		if plan.network {
			netCtx, netCancel := context.WithTimeout(ctx, 5*time.Second)
			networkReport = networkManager.Inspect(netCtx)
			netCancel()
		} else if plan.metrics {
			networkReport = networkManager.SampleTraffic(networkReport)
		}
		if !plan.metrics {
			if ring != nil && plan.supervision {
				showRing(installation.ObserveHealth(ctx))
			}
			return ctx.Err()
		}
		h := hostInspector.Inspect(ctx, paths.StateDir)
		deployment := installation.Observe(ctx)
		showRing(deployment)
		catalog, services := installation.ObserveServiceCatalog(ctx)
		external := installation.ObserveExternal(ctx)
		if err := metricStore.Append(metricFrame(time.Now(), h, deployment, services, external, networkReport)); err != nil {
			logger.Warn("Enregistrement des métriques impossible", "error", err)
		}
		mu.Lock()
		status.Installation = deployment
		status.Services = retainServiceObservations(status.Services, services)
		status.ServiceCatalog = catalog
		if !external.Busy {
			status.DockerServices = external
		}
		status.DockerServices.Busy = external.Busy
		status.Host = h
		status.Network = networkReport
		mu.Unlock()
		feed.Observe(h, deployment, services, external)
		return ctx.Err()
	}
	observeCycle := func(ctx context.Context) error { return observe(ctx, true) }
	if err := service.Cycle(serviceCtx, observeCycle, probe, func(string) error { return nil }); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("démarrage : %w", err)
	}
	if err := service.Notify("READY=1\nSTATUS=Interface disponible ; observation de l'hôte active"); err != nil {
		return err
	}
	if journal != nil {
		go journal.Run(serviceCtx, loaded.Observation, func(err error) {
			logger.Error("Application des réglages des journaux système impossible", "error", err)
		})
	}
	logger.Log(ctx, logs.LevelNotice, "Jeehost démarré", "version", buildinfo.Version, "listen", loaded.Config.HTTPSAddress(), "observation", loaded.Observation)
	cellularDone = make(chan struct{})
	go func() {
		defer close(cellularDone)
		initial, cancel := context.WithTimeout(serviceCtx, 6*time.Second)
		cellularManager.Refresh(initial)
		cancel()
		networkManager.RunMonitor(serviceCtx, func(ctx context.Context) {
			cellularManager.Tick(ctx)
			feed.Network(networkManager.PriorityStatus(), cellularManager.Status().Phase)
		})
	}()
	go updates.Automatic.Run(serviceCtx, func(err error) { logger.Warn("Mise à jour automatique de Jeehost différée", "error", err) })
	rebootScheduleDone := make(chan struct{})
	go func() {
		defer close(rebootScheduleDone)
		rebootScheduler.Run(serviceCtx, func(err error) { logger.Warn("Redémarrage planifié indisponible", "error", err) })
	}()
	defer func() {
		cancel()
		<-rebootScheduleDone
	}()
	go eepromManager.RunChecks(serviceCtx, func(err error) {
		if !errors.Is(err, lock.ErrBusy) {
			logger.Warn("Vérification EEPROM différée", "error", err)
		}
	})
	go installation.RunImageUpdates(serviceCtx, func(err error) { logger.Warn("Vérification ou mise à jour d’images différée", "error", err) })
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-errorsCh:
			if !errors.Is(err, http.ErrServerClosed) {
				return err
			}
			return nil
		case <-ringTicks:
			sampleLink()
			refreshRing()
			continue
		case <-viewers.wake:
			// A returning viewer refreshes telemetry in this same goroutine,
			// without moving safety deadlines or emitting an extra watchdog pulse.
			if viewers.active() {
				if err := observe(serviceCtx, false); err != nil && ctx.Err() == nil {
					logger.Error("Reprise des relevés en échec", "error", err)
				}
			}
			continue
		case <-ticker.C:
		}
		if err := service.Cycle(serviceCtx, observeCycle, probe, service.Notify); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			logger.Error("Contrôle de vie en échec ; watchdog non alimenté", "error", err)
		}
	}
}
