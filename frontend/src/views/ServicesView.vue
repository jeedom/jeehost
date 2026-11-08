<script setup lang="ts">
defineProps({active: String});
</script>

<template>
<div id="panel-services" role="tabpanel" aria-labelledby="tab-services" tabindex="0" :hidden="active !== 'services'">
      <section class="activity docker-engine" aria-labelledby="docker-engine-title">
        <div class="section-head"><h2 id="docker-engine-title">Moteur Docker</h2><span class="pill" id="docker-state">…</span></div>
        <div class="engine-info"><p id="docker-version">…</p><dl><div><dt>API du moteur</dt><dd id="docker-api">…</dd></div></dl><div class="update-actions"><button id="docker-install" data-icon="mdiDownload" disabled>Installer Docker</button><button id="docker-start" data-icon="mdiPlay" class="secondary" disabled>Démarrer Docker</button></div></div>
        <p id="docker-detail" class="muted">Vérification du moteur local…</p>
        <p id="docker-error" class="notice error" role="alert" hidden></p>
      </section>
      <section class="activity" aria-labelledby="images-check-title">
        <div class="section-head"><h2 id="images-check-title">Images Jeedom et services</h2><button id="images-check" data-icon="mdiMagnify" class="secondary" disabled>Vérifier toutes les images</button></div>
        <p id="images-check-summary" class="hint" aria-live="polite">Vérification automatique toutes les six heures.</p>
        <p id="images-check-error" class="notice error" role="alert" hidden></p>
      </section>
      <div id="catalog-services" class="docker-services"></div>
 <p id="service-catalog-error" class="notice error" role="alert" hidden></p>
 <div id="docker-services" class="docker-services"></div>
      <p id="docker-services-error" class="notice error" role="alert" hidden></p>
    <section class="activity" aria-labelledby="storage-title">
        <div class="section-head"><div><h2 id="storage-title">Images et volumes</h2></div><div class="update-actions"><button id="storage-refresh" data-icon="mdiMagnify" class="secondary" disabled>Actualiser</button><button id="storage-clean" data-icon="mdiTrashCanOutline" class="secondary danger" disabled>Nettoyer les images</button></div></div>
        <dl class="service-details storage-totals"><div><dt>Total des images</dt><dd id="storage-images">Non mesuré</dd></div><div><dt>Volumes</dt><dd id="storage-volumes">Non mesuré</dd></div><div><dt>Images inutilisées</dt><dd id="storage-unused">Non mesuré</dd></div><div><dt>Gain estimé</dt><dd id="storage-reclaimable">Non mesuré</dd></div></dl>
        <p id="storage-message" class="muted" role="status" hidden></p>
        <details id="storage-candidates" hidden><summary>Images proposées au nettoyage</summary><ul id="storage-list" class="storage-image-list"></ul></details>
        <div id="storage-error" class="notice error" role="alert" hidden></div>
      </section>
    </div>
</template>
