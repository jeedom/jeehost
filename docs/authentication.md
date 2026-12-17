# Accéder à Jeehost

Ouvrez `https://IP-DE-LA-MACHINE:81`, puis utilisez le compte **root** et le
mot de passe root de la machine. Ce mot de passe est distinct de celui de Jeedom
et de celui de votre utilisateur habituel.

Si vous ouvrez `http://IP-DE-LA-MACHINE:81`, Jeehost vous redirige automatiquement
vers la même adresse en HTTPS avant la connexion.

Sur Debian, si root est verrouillé ou sans mot de passe, utilisez votre accès
administrateur pour en définir un avec `sudo passwd root`, puis reconnectez-vous.

Une alerte de certificat peut apparaître : vérifiez que l’adresse correspond
à votre machine avant de continuer. **Hôte → Accès HTTPS** permet de télécharger
le certificat à approuver sur vos appareils.

## Changer le mot de passe

Cliquez sur **Mot de passe** dans l’en-tête.
Le changement concerne aussi les autres accès au compte root de la machine.
Les connexions web existantes sont fermées.

Les mots de passe d’usine `jeedom` et `Mjeedom96` imposent un remplacement avant
l’accès à l’interface et à ses fonctions. Choisissez un mot de passe personnel
différent d’au moins huit caractères.

## Mot de passe oublié

Sur une Luna compatible, cliquez sur **Mot de passe oublié**, puis suivez
les instructions. Appuyez brièvement sur **Alimentation**, jamais sur **Reset**.
Sur l’image Debian native, les six voyants passent au **violet fixe** quand
Jeehost attend votre confirmation. Relâchez **Alimentation** en moins d’une
seconde. L’anneau reprend son affichage dès la confirmation, à l’annulation
ou au bout des deux minutes accordées pour appuyer.
Conservez le nouveau mot de passe avant de fermer la fenêtre. Il s’applique
au compte root de Jeehost et de SSH. Le mot de passe administrateur de Jeedom est indépendant.

Une seule demande peut être en attente. Si une demande se termine sans appui,
une nouvelle demande n’est possible qu’après une courte attente, de quelques
minutes au plus. Un appui court approuve la demande en cours, quel que soit
l’appareil qui l’a lancée : n’appuyez que pendant votre propre demande.

Si cette récupération n’est pas proposée, utilisez votre accès administrateur
à la machine ou demandez de l’aide à son installateur.

## Accès avancés

**Clés SSH** gère les clés d’accès à la machine. Conservez toute clé privée
téléchargée : elle n’est fournie qu’une fois.

**Console** donne un accès administrateur complet à la machine.
Utilisez-la uniquement si vous connaissez les commandes à exécuter.
