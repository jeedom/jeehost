<script setup lang="ts">
defineProps({active: String});
</script>

<template>
<div id="panel-reseau" role="tabpanel" aria-labelledby="tab-reseau" tabindex="0" :hidden="active !== 'reseau'">
      <section class="activity network-connections" aria-labelledby="connections-title">
        <div class="section-head"><div><h2 id="connections-title">Connexions</h2></div><span id="connections-count" class="pill">Lecture…</span></div>
        <p id="network-priority" class="muted" role="status"></p>
        <div id="connections-list" class="connection-grid" aria-live="polite"><p class="empty">Lecture des connexions…</p></div>
      </section>
      <section class="activity network-panel" aria-labelledby="network-title">
        <div class="section-head"><div><h2 id="network-title">Réglages réseau</h2></div><button id="network-refresh" data-icon="mdiRefresh" class="secondary">Actualiser</button></div>

        <div id="network-manager-panel" class="notice" role="status" hidden>
          <strong>Gestionnaire réseau</strong>
          <p id="network-manager-reason"></p><p id="network-manager-reboot"></p>
          <div class="update-actions"><button id="network-manager-install" data-icon="mdiDownload" type="button">Installer NetworkManager</button><button id="network-manager-cancel" data-icon="mdiClose" class="secondary" type="button" hidden>Annuler la préparation</button><a id="network-manager-host" data-icon="mdiOpenInNew" class="button-link" href="#hote" hidden>Redémarrer depuis Hôte</a></div>
        </div>
        <p id="network-message" class="hint" role="status" hidden></p><div id="network-error" class="notice error" role="alert" hidden></div>
        <label class="automatic-toggle"><input id="network-internet-check" type="checkbox" checked disabled aria-describedby="network-internet-check-hint"><span>Vérifier l’accès Internet</span></label>
        <p id="network-internet-check-hint" class="hint">Sans contrôle Internet, Jeehost privilégie Ethernet, puis le Wi-Fi client selon les routes disponibles. La 4G reste disponible en secours.</p>
        <label class="network-label" for="network-interface">Connexion à configurer</label><select id="network-interface"></select>
        <p id="network-hotspot-note" class="hint" hidden>La connexion du hotspot se règle dans Hotspot Wi-Fi.</p>
        <p id="network-summary" class="network-summary muted" hidden></p>
        <p id="network-reason" class="hint"></p>
        <section id="wifi-panel" class="network-subsection" aria-labelledby="wifi-title" hidden>
          <div class="section-head"><div><h3 id="wifi-title">Connexion Wi-Fi</h3></div><div class="update-actions"><button id="wifi-scan" data-icon="mdiWifi" class="secondary" type="button">Rechercher</button><button id="wifi-disconnect" data-icon="mdiWifiOff" class="secondary" type="button">Déconnecter</button></div></div>
          <p id="wifi-state" class="muted"></p><div id="wifi-networks" class="wifi-networks"></div>
          <form id="wifi-form" class="network-form">
            <div class="network-fields"><div><label for="wifi-ssid">Nom du réseau Wi-Fi</label><input id="wifi-ssid" maxlength="32" required autocomplete="off" spellcheck="false"></div><div><label for="wifi-security">Sécurité</label><select id="wifi-security"><option value="wpa-psk">WPA / WPA2 personnel</option><option value="sae">WPA3 personnel</option><option value="open">Réseau ouvert</option></select></div><div><label for="wifi-password">Mot de passe</label><input id="wifi-password" type="password" autocomplete="new-password" minlength="8" maxlength="64" required></div></div>
            <button id="wifi-connect" data-icon="mdiWifi" type="submit">Connecter</button>
          </form>
        </section>
        <div id="network-ip-settings" class="network-subsection"><h3>Adresse IP et DNS</h3>
        <form id="network-form" class="network-form">
          <div class="network-choice-grid"><div><label for="network-mode">Adresse IPv4</label><select id="network-mode"><option value="dhcp">Automatique (DHCP)</option><option value="static">Adresse IP fixe</option></select></div><div><label for="network-dns-mode">DNS IPv4</label><select id="network-dns-mode"><option value="auto">Automatique (DHCP)</option><option value="manual">Serveurs personnalisés</option></select></div></div>
          <div id="network-static" class="network-fields" hidden>
            <div><label for="network-address">Adresse IP (ex. 192.168.1.20/24)</label><input id="network-address" placeholder="192.168.1.20/24" autocomplete="off" spellcheck="false"></div>
            <div><label for="network-gateway">Adresse du routeur</label><input id="network-gateway" placeholder="192.168.1.1" autocomplete="off" spellcheck="false"></div>
          </div>

          <div id="network-dns-fields" hidden><label for="network-dns">Serveurs DNS IPv4</label><input id="network-dns" placeholder="192.168.1.1, 1.1.1.1" autocomplete="off" spellcheck="false"><p class="hint">Adresses séparées par des virgules.</p></div>
          <p id="network-dns-hint" class="hint"></p>
          <p id="network-preview" class="hint"></p><button id="network-apply" data-icon="mdiCheck" type="submit" disabled>Appliquer</button>
        </form>
        </div>
      </section>
      <section id="hotspot-panel" class="activity" aria-labelledby="hotspot-title" hidden>
        <div class="section-head"><h2 id="hotspot-title">Hotspot Wi-Fi</h2><span id="hotspot-state" class="pill neutral"></span></div>
        <p id="hotspot-reason" class="hint" role="status"></p>
        <div class="update-actions"><button id="hotspot-install" data-icon="mdiDownload" type="button" hidden>Installer la prise en charge du hotspot</button><button id="hotspot-client-disable" data-icon="mdiWifiOff" type="button" class="secondary" hidden>Désactiver les connexions Wi-Fi</button></div>
        <form id="hotspot-form" class="network-form" hidden>
          <div id="hotspot-overview" class="hotspot-overview">
            <div class="network-choice-grid hotspot-settings-grid">
              <div><label for="hotspot-ssid">Nom du réseau</label><p id="hotspot-current-ssid" class="hotspot-value"></p><input id="hotspot-ssid" required maxlength="32" autocomplete="off" spellcheck="false" placeholder="Jeehost" hidden></div>
              <div><label for="hotspot-security">Sécurité Wi-Fi</label><p id="hotspot-current-security" class="hotspot-value"></p><select id="hotspot-security" hidden><option value="wpa-psk">WPA2 personnel</option></select><p id="hotspot-security-hint" class="hint" hidden></p></div>
              <div><label for="hotspot-interface">Interface Wi-Fi</label><p id="hotspot-current-interface" class="hotspot-value"></p><select id="hotspot-interface" required hidden></select></div>
              <div id="hotspot-address-field"><span class="network-field-label">Adresse du hotspot</span><p id="hotspot-current-address" class="hotspot-value"></p></div>
            </div>
            <div class="hotspot-credential">
              <label id="hotspot-password-label" for="hotspot-saved-password">Mot de passe enregistré</label>
              <div id="hotspot-saved-password-field" class="network-secret-field"><input id="hotspot-saved-password" type="password" data-secret readonly autocomplete="off" placeholder="••••••••"><button id="hotspot-saved-password-toggle" data-icon="mdiEyeOutline" class="secondary" type="button" aria-controls="hotspot-saved-password" aria-pressed="false">Afficher</button></div>
              <div id="hotspot-password-field" class="network-secret-field" hidden><input id="hotspot-password" type="password" data-secret required minlength="8" maxlength="64" autocomplete="new-password"><button id="hotspot-password-toggle" data-icon="mdiEyeOutline" class="secondary" type="button" aria-controls="hotspot-password" aria-pressed="false">Afficher</button></div>
              <p id="hotspot-password-hint" class="hint" hidden></p><p id="hotspot-password-error" class="notice error" role="alert" hidden></p>
            </div>
          </div>
          <div id="hotspot-reservations" class="hotspot-reservations" hidden>
            <h3>Réservations DHCP</h3>
            <p id="hotspot-reservations-error" class="notice error" role="alert" hidden></p>
            <div id="hotspot-reservation-rows"></div>
            <button id="hotspot-reservation-add" type="button" class="secondary" data-icon="mdiPlus">Ajouter une réservation</button>
          </div>
          <p id="hotspot-sharing-hint" class="hint" hidden>Partage la connexion Ethernet ou 4G. Déconnectez d’abord le Wi-Fi client.</p>
          <div class="update-actions"><button id="hotspot-edit" data-icon="mdiPencilOutline" type="button" class="secondary" hidden>Modifier le hotspot</button><button id="hotspot-stop" data-icon="mdiStop" type="button" class="secondary danger" hidden>Désactiver le hotspot</button><button id="hotspot-cancel-edit" data-icon="mdiClose" class="secondary" type="button" hidden>Annuler</button><button id="hotspot-start" data-icon="mdiWifi" type="submit" hidden>Activer le hotspot</button></div>
        </form>
      </section>
      <section id="cellular-panel" class="activity" aria-labelledby="cellular-title" hidden>
        <div class="section-head"><h2 id="cellular-title">Secours 4G</h2><button id="cellular-refresh" data-icon="mdiRefresh" class="secondary" type="button">Actualiser</button></div>
        <p id="cellular-state" role="status"></p><p id="cellular-reason" class="hint"></p>
        <p id="cellular-message" class="hint" role="status" hidden></p><p id="cellular-error" class="notice error" role="alert" hidden></p>
        <div class="update-actions"><button id="cellular-install" data-icon="mdiDownload" type="button">Installer la prise en charge 4G</button><button id="cellular-power" data-icon="mdiPower" type="button" class="secondary" hidden>Allumer le modem Luna</button></div>
        <form id="cellular-form" class="network-form" hidden>
          <div class="network-fields">
            <div><label for="cellular-modem">Modem</label><select id="cellular-modem" required></select></div>
            <div><label for="cellular-apn">APN de l’opérateur (facultatif)</label><input id="cellular-apn" maxlength="100" autocomplete="off" spellcheck="false" placeholder="Par défaut si vide"></div>
            <div><label for="cellular-pin">Code PIN de la SIM</label><input id="cellular-pin" type="password" data-secret inputmode="numeric" minlength="4" maxlength="8" pattern="[0-9]{4,8}" autocomplete="new-password"></div>
          </div>
          <details><summary>Identifiants opérateur, si nécessaires</summary><div class="network-fields">
            <div><label for="cellular-username">Identifiant</label><input id="cellular-username" maxlength="128" autocomplete="off"></div>
            <div><label for="cellular-password">Mot de passe</label><input id="cellular-password" type="password" data-secret maxlength="128" autocomplete="new-password"></div>
          </div></details>
          <p class="hint">La 4G prend le relais si Ethernet et Wi-Fi n’ont plus Internet. Réservez le modem à cet usage : le plugin SMS peut entrer en conflit.</p>
          <div class="update-actions"><button id="cellular-save" data-icon="mdiCheck" type="submit">Activer le secours automatique</button><button id="cellular-disable" data-icon="mdiStop" type="button" class="secondary">Désactiver le secours</button></div>
        </form>
      </section>
    </div>
</template>
