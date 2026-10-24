# Gestionnaire constructeur Luna

`battery_power_switch` est la copie exacte (3 348 octets) du script de
[`jeedom/plugin-luna`, commit `b0271051fe866fbb72a77b012cf9342e56292310`](https://github.com/jeedom/plugin-luna/blob/b0271051fe866fbb72a77b012cf9342e56292310/data/patchs/root/etc/rc.button/battery_power_switch).

SHA-256 : `3d61da75db5c68066bfef7e9f1f8b0a558b45f0245cd556a53041702bfc85eb3`.

Les tests le lisent et vérifient la préservation de son contenu après insertion
du hook. Ils n'exécutent jamais ses commandes (batterie, arrêt ou reset usine).
Un contrôle `sh -n` vérifie uniquement la syntaxe.

Pour prendre en charge une nouvelle version, qualifier son contenu et ses
événements puis mettre à jour l'empreinte autorisée et les fixtures de régression.
