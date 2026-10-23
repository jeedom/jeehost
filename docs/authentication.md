# Accès sécurisé à Jeego — 0.16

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
