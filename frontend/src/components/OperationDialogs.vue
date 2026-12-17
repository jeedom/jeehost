<template>
  <dialog id="hotspot-clients-dialog" aria-labelledby="hotspot-clients-title">
    <div class="section-head"><h2 id="hotspot-clients-title">Clients du hotspot</h2><button id="hotspot-clients-close" data-icon="mdiClose" class="secondary" type="button">Fermer</button></div>
    <p id="hotspot-clients-message" class="hint" role="status"></p>
    <div class="hotspot-clients-table-wrap" tabindex="0" role="region" aria-label="Liste des clients connectés" hidden>
      <table class="hotspot-clients-table"><thead><tr><th scope="col">Nom du client</th><th scope="col">Adresse MAC</th><th scope="col">Adresse IP</th></tr></thead><tbody id="hotspot-clients-rows"></tbody></table>
    </div>
  </dialog>
  <dialog id="container-info-dialog" aria-labelledby="container-info-title">
    <div class="section-head"><h2 id="container-info-title">Configuration du conteneur</h2><button id="container-info-close" data-icon="mdiClose" class="secondary" type="button">Fermer</button></div>
    <p id="container-info-message" class="hint" role="status"></p>
    <div id="container-info-error" class="notice error" role="alert" hidden></div>
    <div id="container-info-content"></div>
    <p class="hint">Les valeurs des variables sont masquées par défaut. Cliquez sur les astérisques ou sur Afficher pour révéler une valeur. Les commandes et labels sont omis.</p>
    <div class="update-actions"><button id="container-info-refresh" data-icon="mdiRefresh" class="secondary" type="button">Actualiser</button></div>
  </dialog>
  <dialog id="hardware-dialog" aria-labelledby="hardware-title">
    <div class="section-head"><h2 id="hardware-title">Informations machine</h2><button id="hardware-close" data-icon="mdiClose" class="secondary" type="button">Fermer</button></div>
    <p id="hardware-message" class="hint" role="status">Lecture du matériel…</p>
    <div id="hardware-error" class="notice error" role="alert" hidden></div>
    <div id="hardware-content"></div>
    <div class="update-actions"><button id="hardware-refresh" data-icon="mdiRefresh" class="secondary" type="button">Actualiser</button></div>
  </dialog>
  <dialog id="service-dialog" aria-labelledby="service-dialog-title">
    <h2 id="service-dialog-title">Ajouter un service</h2>
    <label for="service-type">Service</label>
    <select id="service-type"></select>
    <div id="service-parameters" class="network-form"></div><div id="service-ports" class="network-form"></div><div id="service-versions" class="network-form"></div>
 <div id="service-setup" class="service-setup"><p id="service-setup-text" class="muted"></p></div>
    <label for="service-version">Version de l’image</label>
    <input id="service-version" maxlength="512" autocomplete="off" spellcheck="false" placeholder="Version par défaut, tag ou sha256:…">
    <div id="service-error" class="notice error" role="alert" hidden></div>
    <div class="update-actions"><button id="service-close" data-icon="mdiClose" type="button" class="secondary">Annuler</button><button id="service-install" data-icon="mdiDownload" type="button" disabled>Installer</button></div>
  </dialog>
  <dialog id="password-dialog" aria-labelledby="password-dialog-title">
    <h2 id="password-dialog-title">Réinitialiser un mot de passe Jeedom</h2>
    <p id="password-message" class="hint" role="status"></p>
    <div id="password-error" class="notice error" role="alert" hidden></div>
    <form id="password-form" hidden>
      <label for="password-user">Compte Jeedom</label>
      <select id="password-user" required></select>
      <label class="password-confirm-label" for="password-confirm"><input id="password-confirm" type="checkbox" required> Je confirme le remplacement du mot de passe de ce compte.</label>
      <div class="update-actions"><button id="password-submit" data-icon="mdiKeyOutline" type="submit" disabled>Générer un nouveau mot de passe</button></div>
    </form>
    <div id="password-result" hidden>
      <p>Mot de passe régénéré pour <strong id="password-login"></strong>. Copiez-le avant de fermer : il ne sera plus affiché ensuite.</p>
      <label for="password-value">Nouveau mot de passe</label>
      <input id="password-value" type="text" readonly autocomplete="off" spellcheck="false">
      <p class="hint">La double authentification et l’activation du compte restent inchangées.</p>
      <div class="update-actions"><button id="password-copy" data-icon="mdiContentCopy" type="button" class="secondary">Copier</button></div>
    </div>
    <div class="update-actions"><button id="password-close" data-icon="mdiClose" type="button" class="secondary">Fermer</button></div>
  </dialog>
  <dialog id="root-recovery-dialog" aria-labelledby="root-recovery-title">
    <h2 id="root-recovery-title">Récupérer l’accès à la Luna</h2>
    <div id="root-recovery-wait">
      <p>Appuyez brièvement sur le bouton <strong>Alimentation</strong>, puis relâchez-le en moins d’une seconde.</p>
      <p class="hint">N’utilisez pas le bouton Reset et ne maintenez pas le bouton enfoncé.</p>
      <p id="root-recovery-status" role="status"></p>
    </div>
    <div id="root-recovery-result" hidden>
      <p>Conservez ce nouveau mot de passe root. Il ne sera plus affiché après la fermeture.</p>
      <label for="root-recovery-password">Nouveau mot de passe</label>
      <input id="root-recovery-password" type="text" readonly autocomplete="off" spellcheck="false">
      <button id="root-recovery-copy" data-icon="mdiContentCopy" type="button" class="secondary">Copier</button>
    </div>
    <p id="root-recovery-error" class="notice error" role="alert" hidden></p>
    <div class="update-actions"><button id="root-recovery-close" data-icon="mdiClose" type="button" class="secondary">Annuler</button></div>
  </dialog>
  <dialog id="ssh-keys-dialog" aria-labelledby="ssh-keys-title">
    <h2 id="ssh-keys-title">Clés SSH de root</h2>
    <p class="hint">Ces clés servent à la connexion SSH. Le serveur SSH doit autoriser la connexion de root par clé.</p>
    <div id="ssh-keys-list" class="ssh-keys-list"></div>
    <form id="ssh-keys-form" class="network-form">
      <input name="username" value="root" autocomplete="username" hidden>
      <div><label for="ssh-key-current">Mot de passe root actuel</label><input id="ssh-key-current" type="password" autocomplete="current-password" maxlength="1024" required></div>
      <div><label for="ssh-key-mode">Action</label><select id="ssh-key-mode"><option value="import">Ajouter ma clé publique</option><option value="generate">Générer une clé et la télécharger</option></select></div>
      <div><label for="ssh-key-name">Nom de la clé</label><input id="ssh-key-name" type="text" maxlength="64" placeholder="Mon ordinateur" required></div>
      <div id="ssh-key-import"><label for="ssh-key-public">Clé publique OpenSSH</label><textarea id="ssh-key-public" rows="3" maxlength="16384" spellcheck="false" placeholder="ssh-ed25519 AAAA…" required></textarea></div>
      <div id="ssh-key-generate" hidden><label for="ssh-key-passphrase">Phrase secrète de la clé (facultative)</label><input id="ssh-key-passphrase" type="password" autocomplete="new-password" minlength="8" maxlength="1024"><p class="hint">La clé privée est téléchargée une seule fois. Si le téléchargement échoue, supprimez la clé de la liste puis générez-en une nouvelle.</p></div>
      <button id="ssh-key-submit" data-icon="mdiDownload" type="submit">Ajouter la clé publique</button>
    </form>
    <p id="ssh-keys-error" class="notice error" role="alert" hidden></p>
    <p id="ssh-keys-message" class="hint" role="status" hidden></p>
    <div class="update-actions"><button id="ssh-keys-close" data-icon="mdiClose" type="button" class="secondary">Fermer</button></div>
  </dialog>

  <dialog id="image-policy-dialog" aria-labelledby="image-policy-title" aria-describedby="image-policy-target">
    <form id="image-policy-form">
      <h2 id="image-policy-title">Mise à jour automatique</h2>
      <p id="image-policy-target" class="muted"></p>
      <label class="automatic-toggle"><input id="image-policy-enabled" type="checkbox"><span>Activer la mise à jour automatique</span></label>
      <div class="network-choice-grid">
        <div><label for="image-policy-time">Heure de mise à jour</label><input id="image-policy-time" type="time" required value="03:00"></div>
        <div><label for="image-policy-delay">Délai de stabilité (heures)</label><input id="image-policy-delay" type="number" min="0" max="8760" step="1" required value="48"></div>
      </div>
      <p id="image-policy-timezone" class="hint"></p>
      <p class="hint">Le délai commence à la première détection de la même image.</p>
      <p id="image-policy-hint" class="hint"></p>
      <p id="image-policy-error" class="notice error" role="alert" hidden></p>
      <div class="update-actions"><button id="image-policy-cancel" data-icon="mdiClose" class="secondary" type="button">Annuler</button><button id="image-policy-save" data-icon="mdiCheck" type="submit">Enregistrer</button></div>
    </form>
  </dialog>
  <dialog id="image-transition-dialog" aria-labelledby="image-transition-title" aria-describedby="image-transition-target">
    <form id="image-transition-form">
      <h2 id="image-transition-title">Changer l’image Jeedom</h2>
      <p id="image-transition-target" class="image-reference"></p>
      <label for="image-transition-strategy">Comment changer l’image ?</label>
      <select id="image-transition-strategy" aria-describedby="image-transition-description">
        <option value="direct">Changer sans sauvegarder</option>
        <option value="backup" selected>Sauvegarder puis changer</option>
        <option value="restore">Réinitialiser et restaurer</option>
      </select>
      <p id="image-transition-description"></p>
      <p class="hint">Jeedom sera temporairement interrompu.</p>
      <div class="update-actions"><button id="image-transition-cancel" class="secondary" type="button">Annuler</button><button id="image-transition-submit" type="submit">Continuer</button></div>
    </form>
  </dialog>
  <dialog id="reset-dialog" aria-labelledby="reset-dialog-title" aria-describedby="reset-losses">
    <form id="reset-form">
      <h2 id="reset-dialog-title">Effacer toutes les données Jeedom ?</h2>
      <p id="reset-losses">Les fichiers, plugins, réglages Jeedom, sauvegardes stockées dans Jeedom et toute la base SQL seront définitivement supprimés. Conservez vos sauvegardes ailleurs avant de continuer. Aucune sauvegarde automatique ne sera créée.</p>
      <p>L’image Docker, Jeehost, les réglages de l’hôte et le mode de supervision sont conservés.</p>
      <label for="reset-confirm">Saisissez RESET pour confirmer</label>
      <input id="reset-confirm" autocomplete="off" spellcheck="false" required pattern="RESET" autofocus>
      <div class="update-actions"><button id="reset-cancel" data-icon="mdiClose" type="button" class="secondary">Annuler</button><button id="reset-submit" data-icon="mdiTrashCanOutline" type="submit" class="danger" disabled>Effacer et réinitialiser</button></div>
    </form>
  </dialog>

</template>
