# Mises à jour automatiques

Les mises à jour automatiques de Jeehost sont activées par défaut.
Vous pouvez les désactiver dans **Hôte → Mise à jour de Jeehost**.

Jeehost vérifie les mises à jour :

- cinq minutes après le démarrage de la machine ;
- puis tous les sept jours.

L’installation automatique concerne les versions **stables** publiées depuis
au moins **48 heures**. Le canal Bêta suspend cet automatisme.
Une opération en cours peut reporter la vérification.

Cela met à jour Jeehost. Les images de Jeedom et des services ont leurs propres réglages ci-dessous.
Les plugins et les paquets du système se mettent à jour séparément.

Le dernier résultat et la prochaine vérification sont affichés dans **Hôte**.
Après un échec, la même version n’est pas réinstallée automatiquement.
Une nouvelle tentative manuelle reste possible.

## Images Jeedom et services

Jeehost recherche les nouvelles images toutes les **six heures**, même lorsque
l’interface est fermée. Une nouvelle image est signalée sur la carte du service.
Dans **Services**, **Vérifier toutes les images** lance immédiatement une recherche
pour Jeedom et tous les services installés, y compris les conteneurs indépendants
et les projets Compose dont les fichiers d’origine sont disponibles.

La mise à jour automatique des images est **désactivée par défaut**.
Pour l’activer :

1. Dans **Accueil → Environnement Jeedom**, ou dans **Images et configuration**
   sur la carte d’un service, cliquez sur **Configurer** dans la ligne
   **Mise à jour automatique**.
2. Activez la mise à jour automatique puis choisissez l’heure, dans le fuseau
   de l’hôte, et le délai de stabilité.
3. Cliquez sur **Enregistrer**. Le résumé de la carte affiche les réglages choisis.
   Chaque service et Jeedom ont leurs propres réglages.

Le délai proposé est de **48 heures** depuis la première détection de la même
image. Si elle change, ce délai repart à zéro. Cela laisse passer un délai
avant installation ; ce n’est pas une validation du fonctionnement de l’image.
Jeehost suit le tag déjà configuré et ne choisit pas une autre version à votre place.
Une image épinglée par digest ne change pas automatiquement.

À l’heure choisie, les services admissibles sont traités un par un. Un service
arrêté ou en maintenance est ignoré. Si une autre opération occupe Jeehost,
le démarrage peut être retardé de dix minutes ; ensuite il attend le lendemain.
Un projet Compose partage un réglage entre ses conteneurs.

**Pour Jeedom, ce mode change uniquement l’image, sans créer de sauvegarde et sans
réinitialiser les données.** Les services conservent également leurs volumes.
Cela ne met à jour ni le Core Jeedom depuis son interface, ni les plugins,
ni les paquets du système.

En cas d’échec ou d’interruption, cette image n’est plus retentée automatiquement.
Consultez **Événements** puis reprenez manuellement l’opération si nécessaire.
Une image différente pourra de nouveau être installée après le délai configuré.
