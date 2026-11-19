package network

import (
	"strings"
	"time"
)

// Les échéances de retour automatique sont persistées en heure murale pour la
// reprise après un crash ou un redémarrage. Tant que le processus vit, elles
// sont aussi gardées en mémoire avec la lecture monotone de time.Now : un saut
// NTP (box sans RTC) ne doit ni annuler une configuration valide ni retarder
// un retour arrière de plusieurs heures.

// armDeadline mémorise l'échéance monotone de key à partir de now, remplace
// les échéances de même préfixe et renvoie la valeur murale UTC à persister.
func (m *Manager) armDeadline(key string, now time.Time, timeout time.Duration) time.Time {
	m.deadlineMu.Lock()
	defer m.deadlineMu.Unlock()
	if m.deadlines == nil {
		m.deadlines = map[string]time.Time{}
	}
	prefix, _, _ := strings.Cut(key, ":")
	for existing := range m.deadlines {
		if strings.HasPrefix(existing, prefix+":") {
			delete(m.deadlines, existing)
		}
	}
	deadline := now.Add(timeout)
	m.deadlines[key] = deadline
	return deadline.UTC()
}

// deadlinePassed utilise l'échéance mémorisée lorsqu'elle existe. Après un
// redémarrage du processus, seule l'échéance persistée reste disponible.
func (m *Manager) deadlinePassed(key string, now, persisted time.Time) bool {
	m.deadlineMu.Lock()
	deadline, ok := m.deadlines[key]
	m.deadlineMu.Unlock()
	if ok {
		return !now.Before(deadline)
	}
	return !now.Before(persisted)
}

func pendingDeadlineKey(id string) string { return "pending:" + id }
func setupDeadlineKey(id string) string   { return "setup:" + id }

// setupMonotonic garde la lecture monotone de l'horloge injectée, contrairement
// à setupClock qui la convertit en UTC pour la persistance.
func (m *Manager) setupMonotonic() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}
