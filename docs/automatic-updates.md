# Mises à jour automatiques de Jeego

Depuis la version 0.21, les mises à jour automatiques sont activées par défaut
sur l’installation standard du service. Le réglage **Hôte → Mise à jour de
Jeego → Mises à jour automatiques** permet de les désactiver. La préférence
persiste après redémarrage et mise à jour.

## Calendrier

- Un démarrage de la box programme un contrôle après cinq minutes. Le démarrage
  de Jeedom n’attend ni GitHub ni un téléchargement.
- Après un contrôle, la prochaine vérification est programmée sept jours plus
  tard. Un redémarrage du seul gestionnaire Jeego conserve cette date et ne
  provoque pas un nouveau contrôle de démarrage.
- Le service doit avoir terminé son démarrage et disposer d’un état valide.
  Une opération en cours, un changement réseau non confirmé ou une demande
  d’arrêt de la box reporte le contrôle. La boucle réessaie chaque minute,
  sans nouvelle requête GitHub tant que l’opération reste occupée.
- Une erreur d’accès à GitHub est enregistrée et une nouvelle vérification
  est programmée une heure plus tard. Elle ne bloque pas le fonctionnement
  de Jeedom. Réactiver l’option programme un contrôle après cinq minutes.

Le contrôle et son résultat apparaissent dans **Événements**. Le panneau Hôte
affiche le dernier contrôle, la prochaine vérification, les erreurs et les
versions bloquées. La boucle fonctionne même sans navigateur ouvert.

## Versions et installation

Seul le canal **stable** autorise les installations automatiques. Choisir le
canal bêta suspend l’automatisme sans changer la préférence enregistrée ni le
canal choisi. Revenir en stable rétablit la planification existante.

Une release doit être publiée depuis au moins **48 heures** selon le champ
`published_at` de GitHub. Une date absente ou future interdit l’installation
automatique. Une release plus récente est signalée et reste en attente du
prochain contrôle. La recherche et l’installation manuelles restent possibles
sans attendre les 48 heures.

L’automatisme réutilise le worker systemd indépendant, le verrou commun,
la vérification SHA-256, le remplacement atomique et la restauration du binaire
précédent. Activation, canal, version attendue, date de publication et blocage
sont revérifiés par le worker avant le téléchargement et avant le remplacement.
Une autre opération peut gagner le passage entre le contrôle et le worker :
le verrou empêche toute exécution concurrente.

La mise à jour remplace uniquement le gestionnaire Jeego et le redémarre.
Elle ne demande pas de mise à jour de Debian, Docker, Jeedom ou des services,
et ne demande pas le redémarrage de leurs conteneurs.

## Échec et retour arrière

Avant de remplacer le binaire, la version visée est inscrite durablement parmi
les versions bloquées. Une installation réussie retire ce blocage. Un échec,
un retour arrière, une coupure électrique ou l’interruption du worker laisse
le blocage actif : les redémarrages suivants ne réinstallent pas automatiquement
la même version. Une autre version stable peut être installée normalement.
Une intervention manuelle permet de retenter explicitement une version bloquée.

La vérification du redémarrage contrôle l’accès au service et la version
exécutée. Elle ne peut pas détecter toutes les régressions fonctionnelles ;
le délai de 48 heures apporte du recul mais ne constitue pas une garantie.

L’état est stocké en mode 0600 dans
`/var/lib/jeego/automatic-update.json`, séparément de la configuration et du
reçu du worker. Un état illisible ou de schéma inconnu suspend l’automatisme
et conserve le fichier. L’accès à un dépôt privé nécessite toujours le token
GitHub de lecture habituel dans `/etc/jeego/github-token`.
