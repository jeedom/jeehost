# Accès sécurisé à Jeego — 0.18

## Première connexion et migration

Ouvrir **`https://IP-DE-LA-BOX:81`**. Le port web existant est conservé
si un autre port avait été configuré. Il utilise désormais uniquement HTTPS :
il n’y a ni écoute HTTP ni redirection sur un second port. Après la mise à jour,
recharger l’interface en remplaçant explicitement `http://` par `https://`.

Chaque box génère sa propre autorité locale et son certificat serveur.
Le navigateur affiche initialement une alerte, car cette autorité n’est pas
connue de l’appareil. Avant d’accepter une exception, vérifier le certificat par
un accès local ou SSH déjà fiable :

```bash
sudo jeego tls info
```

Comparer l’**empreinte SHA-256 serveur** avec celle du certificat affiché par le
navigateur. Une exception de navigateur ne remplace pas cette vérification.
Pour supprimer les alertes, télécharger le certificat depuis **Hôte → Accès HTTPS**,
comparer son empreinte avec **certificat à importer** dans cette même commande,
puis l’ajouter aux autorités de confiance de chaque appareil utilisé. Sur iOS,
l’installation d’un profil de certificat et l’activation de sa confiance complète
sont deux étapes distinctes dans Réglages. L’installation ne peut pas être imposée
à distance par Jeego.

L’autorité locale est conservée dix ans ; les certificats serveur durent
90 jours et sont renouvelés avant expiration. Un changement d’adresse IP ou de
nom d’hôte ajoute les nouvelles adresses au certificat, sans changer l’autorité.
Une exception portant seulement sur le certificat serveur peut devoir être
renouvelée ; l’approbation de l’autorité évite ce problème.

## Identifiants et session

L’utilisateur initial et unique est **root**, avec son mot de passe **Debian**.
Ce n’est pas un compte Jeedom. PAM vérifie le mot de passe puis la validité et
les restrictions du compte. Un compte verrouillé, sans mot de passe ou expiré
ne donne pas accès à l’interface. Il faut alors corriger le compte depuis un
accès système existant, par exemple `sudo passwd root` depuis un compte sudo.
Jeego n’active jamais root et ne crée aucun mot de passe par défaut.

Au démarrage standard du service sur une Luna reconnue, Jeego vérifie une fois
le mot de passe usine connu, uniquement si le hook de récupération physique est
installé et disponible. Si PAM le reconnaît, Jeego le remplace par un secret
aléatoire de 192 bits, révoque les sessions et ne conserve ni n’affiche ce secret.
Le propriétaire ouvre **Mot de passe oublié**, puis effectue l’appui bref sur
**Alimentation** décrit ci-dessous pour générer et afficher son propre nouveau
mot de passe. Il ne faut pas utiliser Reset.

Un mot de passe déjà personnalisé ou un compte verrouillé est préservé. Sans
bouton exploitable, sur une autre machine ou avec des chemins de développement,
aucun remplacement automatique n’est tenté. Une erreur PAM ou de changement
est signalée dans le journal du service ; Jeego conserve les restrictions de
connexion au mot de passe usine. Le contrôle est refait au prochain démarrage,
sans fichier marqueur qui pourrait empêcher de traiter une image clonée.

Lorsqu’une connexion PAM utilise le mot de passe usine connu des images Jeedom,
elle ouvre une **session limitée au changement de mot de passe**. La console,
les téléchargements, l’état de la box et toutes les autres opérations privées
sont bloqués côté serveur jusqu’au changement. Fermer le formulaire ne lève pas
cette restriction. Un nouveau mot de passe ne peut pas être une valeur usine.
La migration vers ce format de sessions invalide une fois les anciennes sessions
Jeego, pour éviter qu’une session créée avant cette protection ne la contourne.

Sur les machines sans remplacement automatique, cette étape ne remplace pas
la personnalisation en fabrication : les autres accès système qui acceptent
encore le mot de passe usine restent concernés.

Une session dure au maximum **24 heures depuis la connexion**, même si la page
reste ouverte et se rafraîchit. La déconnexion la révoque immédiatement.
Les sessions survivent à un redémarrage de Jeego dans leur durée restante.
Les tentatives de connexion sont limitées ; le mot de passe n’est jamais stocké
par Jeego ni placé dans les arguments d’un processus, les tâches ou les journaux.

**Mot de passe** dans l’en-tête permet de changer le mot de passe root avec
l’ancien mot de passe et une double saisie du nouveau (huit caractères minimum,
puis règles PAM de Debian). Cela change également le mot de passe utilisé par
les autres accès système. Après réussite, toutes les sessions Jeego et leurs
consoles sont fermées. Une modification externe du fichier des comptes protégés
invalide également les sessions lors du contrôle suivant.

## Mot de passe oublié sur Luna — validation matérielle en attente

L’identification automatique combine les relevés d’une Luna et son gestionnaire
constructeur connu :

- `model` : `Rockchip RK3328 EVB` ;
- `compatible` : `rockchip,rk3328-evb`, puis `rockchip,rk3328` ;
- `/etc/rc.button/battery_power_switch` régulier, sûr, exécutable, appartenant à
  root, avec l’empreinte exacte du script constructeur Luna pris en charge.

Les propriétés Device Tree sont lues sous `/sys/firmware/devicetree/base`, avec
leurs séparateurs NUL. Ces valeurs Rockchip sont génériques : elles ne suffisent
jamais sans le script constructeur reconnu. La seule présence du bouton, son
nom, sa taille, le hostname ou l’installation du plugin ne suffisent pas non plus.
Les fichiers modifiables par d’autres utilisateurs et les liens symboliques sont
refusés. Les essais physiques du parcours sur une box réelle restent à réaliser.

Le profil explicite `/etc/jeego/hardware` contenant exactement `luna`, propriétaire
root et non modifiable par les autres utilisateurs, reste disponible pour les
images personnalisées explicitement qualifiées. Il n’est jamais créé automatiquement.
Un profil présent mais invalide ou non sûr interdit aussi la détection automatique.
Même avec ce profil,
l’absence de `/etc/rc.button/battery_power_switch` sûr et exécutable désactive
le parcours. Aucun réglage public ou navigateur ne permet de déclarer une Luna.

Sur une box reconnue et intégrée :

1. « Mot de passe oublié » crée une demande de deux minutes, liée au navigateur
   par un cookie HTTPS privé et un jeton de protection. Une seule demande peut
   être active ; un autre navigateur ne peut ni la consulter ni la consommer.
2. Le propriétaire appuie sur **Alimentation**, puis relâche en moins d’une
   seconde. Ne pas utiliser Reset. Un appui commencé avant la demande, un
   relâchement isolé et un appui long ne valident rien.
3. Le script passe les événements à `jeego _luna-button` via le socket Unix root.
   Cette route refuse les clients réseau, même authentifiés. Elle n’existe pas
   dans l’API machine Jeedom.
4. Après l’appui, le navigateur dispose de trente secondes pour consommer
   l’autorisation. Jeego remplace le mot de passe root par un secret aléatoire
   de 192 bits, révoque toutes les sessions web/consoles et renvoie ce secret
   uniquement dans la réponse finale. Aucune connexion automatique n’est créée.
5. L’utilisateur conserve le mot de passe affiché puis se reconnecte normalement.
   Le fermer, recharger la page ou perdre la réponse exige une nouvelle récupération.

Les demandes et autorisations sont uniquement en mémoire et disparaissent au
redémarrage. Aucun nouveau mot de passe n’est écrit dans un journal, un fichier
Jeego, une tâche, localStorage ou sessionStorage. Le compte root volontairement
verrouillé, sans mot de passe ou expiré n’est pas activé par cette récupération.
Une modification des comptes système pendant la demande invalide celle-ci.

Le hook conserve le corps et les permissions du script constructeur. Hors demande,
le comportement précédent reste exécuté. Pendant la demande, un appui capturé et
son relâchement sont consommés, y compris après annulation ou expiration, pour
ne pas déclencher batterie/reboot/arrêt/reset usine. Un appui long n’autorise
jamais le changement de mot de passe. Jeego vérifie périodiquement le hook et
le rétablit si une mise à jour du plugin recopie le script original ; tant que
le hook manque, la récupération n’est pas proposée.

Le script constructeur de 3 348 octets provient de
[`jeedom/plugin-luna`, commit `b0271051fe866fbb72a77b012cf9342e56292310`](https://github.com/jeedom/plugin-luna/blob/b0271051fe866fbb72a77b012cf9342e56292310/data/patchs/root/etc/rc.button/battery_power_switch).
Son empreinte SHA-256 avant insertion du hook Jeego est :

```text
3d61da75db5c68066bfef7e9f1f8b0a558b45f0245cd556a53041702bfc85eb3
```

Pour qualifier une autre image, relever les propriétés et vérifier le script
constructeur **avant l’intégration** du hook :

```bash
tr '\000' '\n' < /sys/firmware/devicetree/base/model
tr '\000' '\n' < /sys/firmware/devicetree/base/compatible
ls -l /etc/rc.button/battery_power_switch
sha256sum /etc/rc.button/battery_power_switch
```

La comparaison automatique retire uniquement le hook exact de Jeego avant le
calcul d’empreinte. Un changement du script constructeur désactive la détection
automatique tant que cette version n’a pas été qualifiée ; une copie de la version
connue par le plugin est réintégrée normalement. Le script d’origine figure dans
les fixtures de tests et n’est jamais exécuté par ces tests.

Pour la qualification matérielle, vérifier les événements `ACTION`/`SEEN`, les appuis courts/longs, les
annulations, les expirations et la coexistence avec le plugin. Aucun reset usine
réel n’est nécessaire pour ces essais : les actions constructeur doivent être simulées.
La génération automatique d’un mot de passe au premier démarrage reste hors périmètre.

## Clés SSH

« Clés SSH » permet, après connexion avec un mot de passe personnel, de :

- ajouter une clé publique OpenSSH nommée ;
- générer une paire Ed25519 et télécharger sa clé privée une seule fois,
  avec une phrase secrète facultative d’au moins huit caractères ;
- supprimer les clés ajoutées par Jeego.

Chaque ajout, génération ou suppression exige une nouvelle vérification PAM du
mot de passe root. La liste n’est lue qu’à l’ouverture de la fenêtre, pas au
démarrage ni pendant le rafraîchissement général. Les clés préexistantes sont
affichées et préservées ; leur suppression reste une opération système explicite.
Les doublons et les options SSH dans une clé importée sont refusés. Les clés
privées ne sont jamais acceptées dans le formulaire d’import.

Seule la clé publique est conservée dans le `authorized_keys` de root. La clé
privée générée n’est ni persistée ni écrite dans un fichier temporaire côté box.
Conserver le téléchargement dans un emplacement privé ; sous Linux/macOS,
appliquer `chmod 600 jeego-root-ed25519` avant son utilisation. En cas de perte
du téléchargement, supprimer l’entrée puis générer une autre paire.

Jeego ne démarre pas SSH et ne modifie pas sa politique d’accès. Le serveur doit
autoriser l’authentification par clé pour root. Les sessions SSH et clés
existantes ne sont pas révoquées par un changement de mot de passe root ; les
clés doivent être retirées séparément et les sessions SSH fermées si nécessaire.
Ces clés n’authentifient pas l’interface web, qui conserve PAM ; passkeys et
authentification web par clé restent hors périmètre.

## Console

L’onglet **Console** ouvre un shell root local au premier accès. Ce terminal
interactif accepte les éditeurs, les séquences de contrôle, Ctrl+C et le
redimensionnement. Il utilise un pseudo-terminal et un WebSocket sécurisé ;
aucun serveur SSH ni mot de passe conservé n’est nécessaire.

Le même shell reste actif lorsque l’utilisateur change d’onglet. **Déconnecter**
le ferme ; **Connecter** ouvre un nouveau shell. Recharger/fermer la page ferme
le terminal. L’expiration de la session, sa révocation et l’arrêt de Jeego
ferment aussi la connexion et le shell. Les programmes explicitement détachés
ou lancés comme services restent sous le contrôle de Linux.

Une console est autorisée par session web, quatre simultanément par box. Le
jeton d’ouverture est lié à la session, valable 30 secondes et utilisable une
seule fois. Les sorties transitent par blocs avec accusé de rendu, sans fichier
complet ni historique de commandes enregistré par Jeego ; le défilement du
navigateur est limité à 2 000 lignes. Le shell peut conserver son historique
selon sa configuration Debian.

## Certificat personnel et nom DNS

Pour utiliser une PKI existante ou un certificat public, ajouter `tls` au fichier
`/etc/jeego/config.json`, en conservant les autres réglages :

```json
{
  "schema_version": 1,
  "web": {"address": "0.0.0.0", "port": 81},
  "api": {"address": "127.0.0.1", "port": 82},
  "tls": {
    "hostname": "jeego.example.com",
    "certificate": "/etc/jeego/tls/fullchain.pem",
    "key": "/etc/jeego/tls/privkey.pem"
  }
}
```

Les deux chemins doivent être absolus et fournis ensemble. Protéger la clé
privée et redémarrer Jeego après installation ou renouvellement du certificat.
Le champ `hostname` autorise exactement ce nom DNS dans la protection Host ;
il ne configure pas le DNS. Il peut aussi être utilisé avec l’autorité locale.
Le certificat doit couvrir le nom ou l’adresse utilisé par le navigateur.
Un certificat personnel invalide bloque le démarrage HTTPS, sans repli en HTTP.

## Exploitation

- `/etc/pam.d/jeego` : politique PAM installée si absente, reprenant les piles
  Debian `common-auth`, `common-account`, `common-password` et
  `common-session-noninteractive`. Un fichier administrateur existant est conservé.
- `/var/lib/jeego/tls/identity.json` : autorité, certificat et clés propres à la
  machine, privés en 0600. Ne jamais distribuer ce fichier dans une image disque
  destinée à plusieurs box. L’identité machine et, lorsqu’il est disponible,
  l’identifiant matériel font renouveler l’identité TLS sur un clone.
- `/var/lib/jeego/web-sessions.json` : identifiants de sessions hachés, CSRF et
  dates d’expiration, en 0600 ; aucun mot de passe ni cookie brut.
- `jeego status` et les commandes CLI restent utilisables par le socket Unix
  réservé à root. L’API machine Jeedom reste séparée sur la boucle locale,
  authentifiée par sa clé Bearer ; elle ne donne aucun accès à la console.

PAM nécessite les bibliothèques système Debian `libpam0g`, `libpam-modules` et
`libpam-runtime`, normalement déjà présentes. L’accès natif utilise `purego`
dans un sous-processus borné à 15 secondes pour isoler les modules PAM du serveur.
Les exécutables restent construits avec `CGO_ENABLED=0`, mais chargent libc/libdl
et libpam du système. Ils sont destinés à Debian, pas à Alpine/musl.
