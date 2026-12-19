<script setup lang="ts">
import HostRebootSchedule from '../components/HostRebootSchedule.vue';

defineProps({active: String});
</script>

<template>
<div id="panel-hote" role="tabpanel" aria-labelledby="tab-hote" tabindex="0" :hidden="active !== 'hote'">

<section class="cards host-cards machine-cards" aria-label="Informations du serveur">
        <article><div class="card-head"><span class="symbol" data-icon="mdiServer" aria-hidden="true"></span><button id="hardware-open" data-icon="mdiInformationOutline" type="button" class="secondary" aria-haspopup="dialog">Info</button></div><p id="machine-type" class="machine-type">…</p><p class="big" id="hostname">…</p><p id="distribution" class="muted">Lecture du système…</p><p id="architecture" class="hint">…</p><div class="divider"></div><dl><div><dt>Redémarrage requis</dt><dd id="reboot">…</dd></div></dl></article>

        <article><div class="card-head"><span class="symbol" data-icon="mdiHarddisk" aria-hidden="true"></span><span id="disk-percent" class="pill">…</span></div><h2>Stockage</h2><p class="big" id="disk">…</p><p class="muted">disponibles sur <span id="disk-total">…</span></p><progress id="disk-meter" max="100" value="0" aria-label="Espace disque utilisé" hidden></progress><dl class="storage-details"><div><dt>Utilisé</dt><dd id="disk-used">…</dd></div><div><dt>Emplacement Jeehost</dt><dd id="disk-path" class="image-reference">…</dd></div></dl></article>
      </section>

<section class="activity host-resources" aria-labelledby="host-resources-title"><div class="section-head"><div><h2 id="host-resources-title">Ressources</h2></div><span id="host-sampled-at" class="hint">Mesure en cours…</span></div><div class="resource-grid">
        <div class="resource-card"><div class="resource-label"><span>Processeur</span></div><p id="host-cpu" class="resource-value">—</p><progress id="host-cpu-meter" max="100" value="0" aria-label="Utilisation du processeur de l’hôte" hidden></progress><p id="host-cpu-detail" class="muted">Mesure en cours…</p></div>
        <div class="resource-card"><div class="resource-label"><span>Mémoire RAM</span><span id="host-memory-percent" class="resource-unit"></span></div><p id="host-memory" class="resource-value">—</p><progress id="host-memory-meter" max="100" value="0" aria-label="Utilisation de la mémoire de l’hôte" hidden></progress><p id="host-memory-detail" class="muted">Mesure en cours…</p></div>
      </div></section>
<div class="panel-grid host-layout">
<div class="settings-stack">
<section class="activity" aria-labelledby="appearance-title">
        <h2 id="appearance-title">Apparence</h2>
        <div class="network-form appearance-fields">
          <div><label for="template-preference">Thème</label><select id="template-preference" aria-describedby="theme-hint"><option value="moderne">Moderne</option><option value="pro">Pro</option></select></div>
          <div><label for="theme-preference">Mode d’affichage</label><select id="theme-preference" aria-describedby="theme-hint"><option value="light">Clair</option><option value="dark">Sombre</option><option value="auto">Automatique</option></select></div>
        </div>
        <p id="theme-hint" class="hint" role="status">Automatique suit le mode clair ou sombre de votre appareil. Ces choix sont propres à ce navigateur.</p>
      </section>
<section class="activity" aria-labelledby="hostname-title">
        <div class="section-head"><div><h2 id="hostname-title">Nom de la machine</h2></div></div>
        <form id="hostname-form" class="network-form">
          <div><label for="hostname-input">Nom de la machine</label><input id="hostname-input" maxlength="64" required autocomplete="off" autocapitalize="none" spellcheck="false" placeholder="jeedom-luna" aria-describedby="hostname-hint" disabled><p id="hostname-hint" class="hint">Lettres, chiffres, tirets et points.</p></div>
          <div class="update-actions"><button id="hostname-save" data-icon="mdiCheck" type="submit" disabled>Enregistrer</button></div>
        </form>

        <p id="hostname-message" class="hint" role="status"></p><div id="hostname-error" class="notice error" role="alert" hidden></div>
      </section>
<section class="activity" aria-labelledby="host-title">
      <div class="section-head"><div><h2 id="host-title">Mises à jour système</h2></div><div class="update-actions"><button id="host-check" data-icon="mdiMagnify" class="secondary" disabled>Rechercher</button><button id="host-update" data-icon="mdiDownload" disabled>Mettre à jour le système</button></div></div>
      <p id="host-message" class="muted" aria-live="polite" hidden></p>
      <details id="host-packages-details" hidden><summary id="host-packages-title">Paquets concernés</summary><ul id="host-packages"></ul></details>
      <div id="host-error" class="notice error" role="alert" hidden></div>
      <div class="divider"></div>
      <div class="section-head">
        <label class="automatic-toggle"><input id="host-unattended" type="checkbox" role="switch" aria-describedby="host-unattended-hint" disabled><span>Mises à jour automatiques</span></label>
        <span id="host-unattended-state" class="pill" role="status">Lecture…</span>
      </div>
      <p id="host-unattended-hint" class="hint">Seuls les correctifs de sécurité de Debian sont installés, sans redémarrage automatique de la box.</p>
      <div class="network-form">
        <div>
          <label for="host-unattended-frequency">Fréquence des mises à jour</label>
          <select id="host-unattended-frequency" aria-describedby="host-frequency-hint" disabled>
            <option value="" disabled>—</option>
            <option value="monthly">Tous les mois</option>
            <option value="weekly">Toutes les semaines</option>
            <option value="daily">Tous les jours</option>
          </select>
          <p id="host-frequency-hint" class="hint">Jeehost attribue un créneau aléatoire propre à cette box.</p>
        </div>
      </div>
      <dl>
        <div><dt>Actualisation des dépôts</dt><dd id="host-unattended-lists">—</dd></div>
        <div><dt>Dernière exécution réussie</dt><dd id="host-unattended-last">—</dd></div>
        <div><dt>Paquets mis à jour</dt><dd id="host-unattended-count">—</dd></div>
      </dl>
      <div id="host-restart-check" class="restart-check" hidden>
        <div>
          <h3>Redémarrage après mise à jour</h3>
          <p id="host-restart-hint" class="hint">Jeehost peut vous prévenir si des services doivent redémarrer, même quand Debian ne le signale pas.</p>
        </div>
        <button id="host-restart-install" type="button" class="secondary" data-icon="mdiBellOutline" aria-describedby="host-restart-hint" aria-haspopup="dialog" disabled>Activer les alertes</button>
      </div>
      <p id="host-unattended-error" class="notice error" role="alert" hidden></p>
    </section>
<section id="eeprom-card" class="activity" aria-labelledby="eeprom-title" hidden>
 <div class="section-head"><div><h2 id="eeprom-title">EEPROM Raspberry Pi <span id="eeprom-indicator" class="pill warn" hidden>Mise à jour disponible</span></h2></div><div class="update-actions"><button id="eeprom-check" data-icon="mdiMagnify" class="secondary" disabled>Rechercher</button><button id="eeprom-update" data-icon="mdiDownload" disabled>Mettre à jour l’EEPROM</button></div></div>
 <p id="eeprom-message" class="muted" aria-live="polite"></p>
 <dl><div><dt>Version active</dt><dd id="eeprom-current">Inconnue</dd></div><div><dt>Version disponible</dt><dd id="eeprom-available">Inconnue</dd></div><div><dt>Canal</dt><dd id="eeprom-channel">Inconnu</dd></div><div><dt>Dernière vérification</dt><dd id="eeprom-checked">Non effectuée</dd></div></dl>
 <p id="eeprom-package" class="hint"></p><p id="eeprom-reboot-hint" class="hint" hidden>Utilisez « Redémarrer la machine » pour appliquer la mise à jour.</p>
 <div id="eeprom-error" class="notice error" role="alert" hidden></div>
</section>
<section class="activity" aria-labelledby="tls-title">
      <div class="section-head"><div><h2 id="tls-title">Accès HTTPS</h2><p id="tls-kind" class="hint"></p></div><a id="tls-download" data-icon="mdiDownload" class="button-link secondary" href="/tls/ca.crt" download="Jeehost-CA.crt">Télécharger le certificat de confiance</a></div>
      <p class="hint">Empreinte SHA-256 du certificat à importer</p><code id="tls-fingerprint" class="tls-fingerprint">Lecture…</code>
    </section>
<section class="activity" aria-labelledby="power-title">
        <div class="section-head"><div><h2 id="power-title">Arrêt et redémarrage</h2></div><div class="update-actions"><button id="host-reboot" data-icon="mdiRestart" class="secondary" disabled>Redémarrer la machine</button><button id="host-poweroff" data-icon="mdiPower" class="secondary danger" disabled>Arrêter la machine</button></div></div>
        <p id="power-message" class="muted" role="status" hidden></p><div id="power-error" class="notice error" role="alert" hidden></div>
        <HostRebootSchedule :active="active === 'hote'" />
      </section>
</div>
<div class="settings-stack">
<section class="activity" aria-labelledby="time-title">
        <div class="section-head"><div><h2 id="time-title">Date et heure</h2></div><span id="time-state" class="pill">Lecture…</span></div>
        <p id="host-clock" class="host-clock">—</p><p id="time-detail" class="muted">Heure de la machine, réglée automatiquement.</p>
        <p id="time-setup-hint" class="hint" hidden></p>
        <button id="time-setup" data-icon="mdiDownload" type="button" hidden disabled>Installer Chrony</button>
        <form id="time-form" class="network-form">
          <div class="time-fields"><div><label for="time-servers">Serveurs de temps (NTP)</label><input id="time-servers" placeholder="0.fr.pool.ntp.org, 192.168.1.1" autocomplete="off" spellcheck="false" disabled><p class="hint">Noms ou IP, séparés par des virgules.</p></div><div><label for="time-zone">Fuseau horaire</label><select id="time-zone" required disabled><option value="">Chargement…</option></select></div></div>
          <div class="update-actions"><button id="time-save" data-icon="mdiCheck" type="submit" disabled>Enregistrer</button><button id="time-sync" data-icon="mdiRefresh" class="secondary" type="button" disabled>Synchroniser</button></div>
        </form>
        <p id="time-message" class="hint" role="status"></p><div id="time-error" class="notice error" role="alert" hidden></div>
      </section>
<section class="activity update-panel" aria-labelledby="update-title"><div class="section-head"><div><h2 id="update-title">Mise à jour de Jeehost</h2></div><div class="update-actions"><select id="update-channel" aria-label="Canal de mise à jour" disabled><option value="stable">Stable</option><option value="beta">Bêta</option></select><button id="update-check" data-icon="mdiMagnify" class="secondary" disabled>Rechercher</button><button id="update-install" data-icon="mdiDownload" hidden disabled>Mettre à jour Jeehost</button></div></div><div class="automatic-update"><label class="automatic-toggle"><input id="update-automatic" type="checkbox" disabled><span>Mises à jour automatiques</span></label><p class="hint">Vérification 5 min après le démarrage, puis chaque semaine. Versions stables disponibles depuis 48 h.</p><p id="update-automatic-status" class="hint" aria-live="polite"></p><p id="update-automatic-error" class="notice error" role="alert" hidden></p></div><p id="update-message" class="muted" aria-live="polite" hidden></p><div id="update-progress" class="update-progress" role="status" hidden><span class="spinner" aria-hidden="true"></span><span id="update-step">Préparation…</span></div><div id="update-error" class="notice error" role="alert" hidden></div></section>
</div>
</div>
    </div>
</template>
