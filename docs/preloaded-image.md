# Image Jeedom préchargée

Une image système peut contenir Jeego, Docker et une image Jeedom déjà chargée.
L'installation Jeedom utilise alors cette version exacte, même si Internet est
disponible. Elle ne cherche pas un tag plus récent. Les vérifications et mises à
jour habituelles restent disponibles après l'installation.

Sans déclaration, Jeego conserve son installation habituelle depuis le registre.
Un tag trouvé dans Docker ne suffit jamais à sélectionner une image préchargée.
Une déclaration présente mais invalide bloque l'installation sans repli réseau.

## Contrat pour le constructeur de l'image système

Installer `/etc/jeego/preloaded-image.json`, fichier régulier appartenant à root,
sans écriture pour le groupe ou les autres utilisateurs. Ses parents doivent
également être contrôlés par root et ne pas être des liens symboliques. Un
répertoire temporaire root avec sticky bit est accepté pour les tests. Le JSON
est strict : pas de champ inconnu, de second document ou de contenu supérieur à
1 Mio.

Exemple de structure (remplacer chaque digest par sa valeur réelle) :

```json
{
  "schema_version": 1,
  "reference": "ghcr.io/jeedom/core:latest",
  "platform": "linux/arm64",
  "image_id": "sha256:<identifiant Docker exact après chargement>",
  "manifest": {
    "digest": "sha256:<manifeste de la plateforme ARM64>",
    "index_digest": "sha256:<index multiarchitecture, facultatif>",
    "config_digest": "sha256:<configuration de cette image ARM64>"
  }
}
```

La configuration Jeedom demandée doit utiliser exactement `reference`. L'image
OS peut donc fournir aussi `/etc/jeego/jeedom.json` avec cette référence, sans
créer de déploiement. La plateforme doit correspondre à celle de Jeego et du
moteur Docker Linux. Les mêmes contrôles existent pour `linux/amd64` dans les
environnements de test.

Les trois digests ont des rôles différents :

| Champ | Identifie |
| --- | --- |
| `manifest.index_digest` | L'index qui regroupe plusieurs architectures ; facultatif pour un manifeste simple. |
| `manifest.digest` | Le manifeste de la plateforme sélectionnée ; c'est la référence de suivi et de retour arrière. |
| `manifest.config_digest` | Le document de configuration associé à ce manifeste. |
| `image_id` | L'identité locale retournée par `docker image inspect`. Selon le stockage Docker, elle peut correspondre au digest de configuration, de manifeste ou d'index. |

Le constructeur doit relever et vérifier l'association manifeste/configuration/
plateforme lors de sa récupération authentifiée depuis le registre, puis relever
l'ID local exact après chargement. La déclaration root est l'attestation du
constructeur ; elle ne constitue pas une signature cryptographique de l'archive.
Jeego vérifie la cohérence de cette déclaration, l'identité locale exacte, Linux,
l'architecture et le HEALTHCHECK avant de créer des ressources. Ne pas utiliser
le digest d'index ou l'ID de configuration à la place du manifeste ARM64.

Les `RepoDigests` locaux ne sont pas nécessaires et Jeego n'en fabrique pas.
Le conteneur est créé avec l'ID Docker exact. Le manifeste de plateforme et la
référence d'origine restent enregistrés séparément pour les comparaisons de
versions, changements d'image et deux images précédentes protégées du nettoyage.

## Chargement et première installation

Utiliser une archive `docker save`, à charger avec `docker load` **avant**
l'installation Jeedom. Le constructeur peut la charger pendant la fabrication
ou confier cette étape au premier démarrage du système, avant l'usage de Jeego.
L'ordre des services du premier démarrage doit garantir que ce chargement est
terminé. Jeego n'importe pas lui-même l'archive. `docker export`/`docker import`
d'un conteneur ne remplace pas ce processus : ils perdent notamment la
configuration de l'image et son HEALTHCHECK.

Ne jamais démarrer l'image Jeedom pendant la fabrication. Ne créer ni conteneur
Jeedom, ni volumes `jeego-jeedom-html` / `jeego-jeedom-mysql`, ni état de
déploiement ou d'identité API provenant d'une autre installation. Jeego crée ses
volumes sans copie des données de l'image. L'image Jeedom initialise MariaDB et
génère son secret propre à l'instance lors de son premier démarrage : ne fournir
aucun mot de passe DB commun ni base initialisée.

La progression indique l'utilisation de l'image préchargée. Les contrôles de
stockage, de port et de conflits de ressources restent actifs. Une interruption
reprend le plan enregistré, avec la même image et les mêmes volumes. Une
modification de la déclaration pendant cette reprise est refusée ; sa suppression
reste possible après persistance du plan vérifié. Après installation, les mises
à jour utilisent les mécanismes normaux et ne réutilisent pas la déclaration
pour imposer l'ancienne image.
