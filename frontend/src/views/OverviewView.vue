<script setup lang="ts">
defineProps({active: String});
</script>

<template>
<div id="panel-accueil" role="tabpanel" aria-labelledby="tab-accueil" tabindex="0" :hidden="active !== 'accueil'">

    <section class="activity install-panel" aria-labelledby="install-title">
      <div class="jeedom-head">
        <div class="instance-heading"><img class="instance-mark" src="/jeedom-symbol.svg" width="46" height="46" alt=""><div><div class="instance-title"><h2 id="install-title">Jeedom</h2><span id="install-state" class="pill">…</span><button id="jeedom-info" data-icon="mdiInformationOutline" class="container-info-button" type="button" aria-label="Configuration du conteneur Jeedom" aria-haspopup="dialog"></button></div></div></div>
        <a id="jeedom-link" data-icon="mdiOpenInNew" class="button-link" href="#" target="_blank" rel="noopener noreferrer" hidden>Ouvrir Jeedom</a>
      </div>
      <p id="core-version-row" class="core-version" hidden>Version <strong id="core-version">Indisponible</strong></p>
      <p id="install-message" class="muted install-message" aria-live="polite">Lecture de l’installation…</p>
      <p id="install-hint" class="hint install-detail">Installe Jeedom et conserve ses données sur cette machine.</p>
      <div id="instance-resources" class="resource-grid instance-resources" aria-label="Ressources utilisées par Jeedom" hidden>
        <div class="resource-card"><div class="resource-label"><span>Processeur</span></div><p id="instance-cpu" class="resource-value">—</p><p id="cpu-detail" class="muted">Mesure en cours…</p></div>
        <div class="resource-card"><div class="resource-label"><span>Mémoire RAM</span><span id="memory-percent" class="resource-unit"></span></div><p id="instance-memory" class="resource-value">—</p><p id="memory-detail" class="muted">Mesure en cours…</p></div>
        <div class="resource-card"><div class="resource-label"><span>Disque</span><span class="resource-unit">Données persistantes</span></div><p id="instance-disk" class="resource-value">—</p><p id="disk-detail" class="muted">Fichiers et base de données</p></div>
      </div>
      <p id="resources-error" class="hint resources-note" role="status" hidden></p>
      <div id="instance-controls" hidden>
        <div class="instance-control-grid">
          <div class="mode-control"><div class="instance-toolbar"><label for="instance-mode">Relance automatique</label><select id="instance-mode" disabled><option value="auto">Automatique</option><option value="manual">Manuel</option><option value="maintenance">Maintenance</option></select><button id="mode-resume" data-icon="mdiPlay" class="secondary" hidden disabled>Quitter la maintenance</button></div><p id="mode-description" class="muted"></p></div>
          <div class="lifecycle-control"><div class="instance-actions"><button id="instance-start" disabled data-icon="mdiPlay">Démarrer</button><button id="instance-stop" class="secondary" disabled data-icon="mdiStop">Arrêter</button><button id="instance-restart" class="secondary" disabled data-icon="mdiRestart">Redémarrer</button><button id="instance-retry" data-icon="mdiRefresh" class="secondary" hidden disabled>Réessayer</button></div></div>
        </div>
        <a class="button-link secondary" data-icon="mdiWrenchOutline" href="#depannage" id="rescue-shortcut" hidden>Dépanner Jeedom</a>
        <p id="recovery-message" class="muted" aria-live="polite" hidden></p>
      </div>
      <div id="instance-error" class="notice error" role="alert" hidden></div>
      <div id="install-error" class="notice error" role="alert" hidden></div>
      <div class="instance-footer">
        <details id="instance-details" class="supervision-diagnostics"><summary>Informations et diagnostic</summary><dl><div><dt>État attendu</dt><dd id="desired-state">…</dd></div><div><dt>État technique</dt><dd id="instance-health">…</dd></div><div><dt>Tentatives Jeehost</dt><dd id="recovery-attempts">…</dd></div><div><dt>Prochain essai</dt><dd id="recovery-next">…</dd></div><div><dt>Dernier résultat</dt><dd id="recovery-result">…</dd></div><div><dt>Dernière mesure des ressources</dt><dd id="resource-sampled-at">…</dd></div><div class="image-detail"><dt>Image déployée</dt><dd id="install-image" class="image-reference"></dd></div></dl></details>
        <a id="install-docker-link" data-icon="mdiOpenInNew" class="button-link" href="#services" hidden>Ouvrir Services</a>
        <button id="install-full" data-icon="mdiDownload" disabled>Installer Jeedom</button>
      </div>
    </section>
    <section class="activity image-panel" aria-labelledby="image-title">
      <div class="section-head"><div><h2 id="image-title">Environnement Jeedom</h2></div><div class="update-actions"><button id="image-check" data-icon="mdiMagnify" class="secondary" disabled>Vérifier l’image</button><button id="image-update" data-icon="mdiDownload" disabled>Mettre à jour l’image</button></div></div>
      <div class="image-summary"><div><span class="hint">Version suivie</span><p id="image-reference" class="image-reference">…</p></div><p id="image-message" class="muted" aria-live="polite">Aucun contrôle effectué.</p></div>

      <details class="image-maintenance"><summary>Images et maintenance</summary><form id="image-version-form" class="network-form image-version-form">
        <label for="image-version">Installer une autre version</label>
        <div class="image-version-fields"><input id="image-version" maxlength="512" autocomplete="off" spellcheck="false" placeholder="4.6.2 ou sha256:…" aria-describedby="image-version-hint" disabled><button id="image-select" data-icon="mdiDownload" type="submit" disabled>Installer cette version</button></div>
        <p id="image-version-hint" class="hint">Numéro de version (ex. 4.6.2) ou digest SHA-256.</p>
      </form><div class="image-history-section"><h3>Images précédentes</h3><ul id="image-history" class="image-history"></ul></div><dl><div><dt>Dépôt</dt><dd id="image-repository" class="image-reference">…</dd></div><div><dt>Plateforme</dt><dd id="image-platform">…</dd></div><div><dt>Image active</dt><dd id="image-active" class="image-reference">…</dd></div><div><dt>Image disponible</dt><dd id="image-available" class="image-reference">…</dd></div><div><dt>Dernier contrôle</dt><dd id="image-checked">Non effectué</dd></div></dl><div class="update-actions"><button id="image-force" data-icon="mdiCubeOutline" class="secondary" disabled>Forcer la recréation</button></div></details>
      <div id="jeedom-image-automatic"></div>
      <div id="image-error" class="notice error" role="alert" hidden></div>
    </section>
    <div class="panel-grid account-grid">
<section class="activity" aria-labelledby="backups-title">
      <div class="section-head"><div><h2 id="backups-title">Sauvegardes</h2></div><button id="backups-refresh" data-icon="mdiRefresh" class="secondary" type="button">Actualiser</button></div>

      <p id="backups-message" class="hint" role="status">Lecture des sauvegardes…</p>
      <div id="backups-error" class="notice error" role="alert" hidden></div>
      <ul id="backups-list" class="backups-list"></ul>
    </section>
<section id="password-panel" class="activity" aria-labelledby="password-title" hidden>
      <div class="section-head"><div><h2 id="password-title">Accès Jeedom</h2></div><button id="password-open" data-icon="mdiKeyOutline" class="secondary" type="button" disabled>Nouveau mot de passe</button></div><p id="password-hint" class="hint" hidden>Démarrez Jeedom pour réinitialiser un mot de passe.</p>

    </section>
</div>

    <section id="reset-panel" class="activity reset-panel" aria-labelledby="reset-title" hidden>
      <div class="section-head"><div><h2 id="reset-title">Réinitialisation</h2></div><button id="reset-open" data-icon="mdiTrashCanOutline" class="secondary danger" disabled>Réinitialiser Jeedom</button></div>

      <p id="reset-message" class="hint">Efface toutes les données Jeedom.</p>
      <div id="reset-error" class="notice error" role="alert" hidden></div>
    </section>
    </div>
</template>
