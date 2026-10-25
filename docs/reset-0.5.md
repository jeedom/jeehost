# Réinitialisation Jeedom — 0.5

Le reset efface définitivement le conteneur géré par Jeego et ses deux volumes
`jeego-jeedom-html` et `jeego-jeedom-mysql`. Cela comprend le code et les réglages
Jeedom, les plugins, les historiques, toute la base SQL et les sauvegardes locales
stockées dans ces volumes. **Aucune sauvegarde automatique n'est créée.**
Conservez une sauvegarde exploitable hors de ces volumes avant de confirmer.

Jeego, son service, son historique, ses fichiers de configuration, Docker et les
réglages réseau de l'hôte sont conservés. Les ressources étrangères sont refusées.
L'image est celle du **digest actif enregistré**, même si son tag pointe désormais
vers une autre version. Le Core obtenu est celui embarqué dans cette image : les
mises à jour faites dans l'ancien Jeedom ne sont pas conservées.

## Utilisation

Dans **Accueil → Réinitialisation**, cliquez sur **Réinitialiser Jeedom**. La
fenêtre présente les pertes et exige la saisie exacte de `RESET`. Annuler ou fermer
la fenêtre n'envoie aucune demande. Le suivi apparaît dans la bannière d'opération
et dans **Historique** ; fermer la page ne coupe pas l'opération.

En CLI, la confirmation équivalente est :

```bash
sudo jeego reset --confirm RESET
```

La commande attend le résultat et renvoie un code non nul en cas d'échec. La
commande sans confirmation n'efface rien ; `--yes` n'est pas accepté pour le reset.
Une commande CLI interrompue laisse son plan durable et peut être reprise.

## Déroulement et protections

1. Vérifier l'état de l'installation, le digest épinglé, l'identité de l'image
   locale, son architecture et son contrôle de santé. Aucun accès au registre,
   téléchargement, mise à jour d'image ou installation APT n'est lancé.
2. Vérifier le conteneur et les deux volumes : identités, labels, pilote local et
   absence d'options de montage externes. Le partage des données avec un autre
   conteneur est autorisé et ne fait l'objet d'aucune vérification Jeego.
3. Enregistrer la confirmation, le mode et une nouvelle identité d'instance, puis
   passer en maintenance et désactiver les relances du conteneur.
4. Arrêter proprement Jeedom/MariaDB, vérifier l'arrêt et supprimer le conteneur
   sans forcer. Supprimer uniquement les deux volumes reconnus, sans forcer un
   volume occupé. Chaque étape est précédée de son enregistrement durable.
5. Recréer les volumes avec la nouvelle identité et le conteneur avec la même image.
   Attendre l'initialisation et la santé, puis rétablir le mode précédent.

Docker peut lui-même refuser la suppression d'un volume nommé encore référencé
par un autre conteneur, même arrêté. Jeego laisse remonter cette erreur native
et conserve le plan de reprise ; il ne supprime pas les conteneurs tiers.

Une instance auparavant arrêtée est démarrée le temps de l'initialisation, puis
arrêtée à nouveau. Le mode maintenance conserve son éventuel mode précédent.
Les verrous d'opération sont communs au web, à la CLI, aux mises à jour et à la
supervision. Un reset en attente bloque l'installation, le pilotage de l'instance
et les maintenances image/hôte ; la supervision ne lance aucune récupération.

## Interruption ou échec

Le plan confirmé reste enregistré dans `deployment.json`. À chaque démarrage du
service, Jeego tente une reprise de ce plan une seule fois. Si Docker ou l'image
locale n'est pas disponible, ou si une ressource est devenue étrangère, la reprise
échoue visiblement et conserve la maintenance. Corrigez la cause puis utilisez
**Reprendre la réinitialisation**, ou :

```bash
sudo jeego reset --resume
```

La reprise ne crée jamais un reset sans confirmation enregistrée. Après un échec
de santé, elle réutilise les nouveaux volumes ; elle ne les efface pas une seconde
fois. Des labels de génération distinguent les anciennes données des nouveaux
volumes lorsqu'une réponse Docker est perdue. Une confirmation web provenant
d'une ancienne instance est refusée, y compris après un reset terminé.

Ne supprimez pas le plan, ne modifiez pas ses phases et ne lancez pas de commandes
Docker concurrentes pendant la reprise. Les verrous Jeego ne contrôlent pas les
actions Docker effectuées directement par un autre administrateur.

## Validation

Les tests automatisés couvrent les modes et états arrêtés, les identifiants
d'images classiques et containerd, l'absence d'accès au registre, les ressources
étrangères, l'autorisation des stockages partagés, les verrous, les confirmations,
la fermeture du navigateur et les interruptions après les mutations Docker (suppression, volumes, création,
démarrage et arrêt final), ainsi que les échecs de santé.

La qualification du reset et de la reprise après coupure électrique sur Luna et
sur des hôtes Debian 11/12/13 réels reste à réaliser. Les tests simulés ne la
remplacent pas.
