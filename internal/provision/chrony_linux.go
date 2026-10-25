package provision

import "context"

// EnsureChrony is opt-in. Debian time daemons conflict at the package level;
// only these replacements are permitted, without purge or autoremove.
func (m Maintainer) EnsureChrony(ctx context.Context, step func(string) error) error {
	if err := step("Préparation de Chrony ; remplacement éventuel des anciens paquets NTP, sans purge"); err != nil {
		return err
	}
	return m.ensurePackagesReplacing(ctx, "Chrony", []string{"chrony"}, []string{"systemd-timesyncd", "ntp", "ntpsec", "openntpd", "ntpd-rs"}, step)
}
