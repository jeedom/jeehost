# Télécharger les journaux

Dans **Logs**, le bouton **Télécharger tous les logs** produit un ZIP contenant :

- les journaux système, noyau, service Jeego et moteur Docker ;
- la sortie standard/erreur du conteneur Jeedom et des services Jeego reconnus ;
- la sortie des autres conteneurs proposés par l’interface (dont Compose) ;
- les fichiers du répertoire `log/` du volume HTML Jeedom, y compris les rotations
  gzip, décompressées avant leur inclusion.

Chaque fichier du ZIP contient au maximum **5 000 000 octets**, après conversion
UTF-8 et masquage. Les fichiers et les sorties Docker gardent leur fin ; les
journaux système sont lus en sens inverse, avec les entrées les plus récentes
en premier. Une ligne coupée par la borne est omise. Le lecteur Docker réduit
le nombre d’entrées demandées si sa limite de transfert est atteinte ; un message
unique démesuré peut rendre cette source indisponible.

Le masquage reconnaît les e-mails, mots de passe étiquetés, clés API/jetons,
identifiants intégrés aux URL, en-têtes d’autorisation/cookies et blocs de clés
privées PEM. Il couvre notamment JSON, affectations, paramètres d’URL et certains
arguments de commande. **Il ne garantit pas l’anonymisation des secrets sans
étiquette ou dans un format inconnu. Relire l’archive avant de la partager.**
Le masque est appliqué aux copies exportées et aux noms de fichiers.

`manifest.json` indique les fichiers inclus, tronqués ou indisponibles. Une source
absente, un journal Docker non pris en charge ou un fichier non sûr n’empêche pas
l’export des autres sources. Seuls les fichiers réguliers sans lien sont lus ;
les liens symboliques, liens physiques, sous-répertoires et fichiers spéciaux sont
écartés. Un `log/` symbolique est également refusé. Les données binaires contenant
des octets nuls sont écartées ; aucun fichier de configuration n’est ajouté.

L’export exige la session web root habituelle. Un export à la fois est autorisé,
avec une collecte de 60 secondes maximum, indépendante du suivi en direct et du
contrôle de santé. Le verrou de lecture protège l’installation pendant la collecte
et est libéré avant l’envoi du ZIP. Une opération concurrente impose de réessayer.
Le ZIP temporaire privé ne contient que les copies masquées et est supprimé après
l’envoi ou une erreur. Aucune archive n’est conservée par Jeego.

L’ensemble reste borné à 100 Mo non compressés et 1 000 fichiers maximum,
manifeste compris. Une marge est réservée au manifeste. Le répertoire Jeedom est
limité à 1 000 entrées examinées ; les gzip sont limités à 100 Mo compressés et
décompressés par source pour éviter une décompression excessive.
