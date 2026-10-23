# Dépendances du terminal

Les fichiers du terminal sont embarqués dans le binaire. Aucun CDN, serveur Node,
installation npm ou téléchargement navigateur n’est nécessaire sur une box.

| Composant | Version | Licence | Fichiers |
| --- | --- | --- | --- |
| [xterm.js](https://github.com/xtermjs/xterm.js) | 6.0.0 | MIT | `xterm.js`, `xterm.css`, `xterm-LICENSE.txt` |
| [addon-fit](https://github.com/xtermjs/xterm.js/tree/master/addons/addon-fit) | 0.11.0 | MIT | `xterm-fit.js`, `xterm-fit-LICENSE.txt` |

Pour reproduire l’import, exécuter `python3 scripts/vendor-terminal.py`.
Les archives npm et leurs empreintes SHA-512 sont épinglées dans le script.

Le JavaScript xterm reçoit un correctif local limité aux quatre créations de
feuilles de style dynamiques : chacune copie le nonce de la réponse HTML.
Cela permet de conserver une CSP sans `unsafe-inline` et sans script inline.
Le parcours Chromium d’authentification/console vérifie l’absence de violation CSP.
Le script refuse une structure inattendue lors d’un changement de version.

Le backend utilise `github.com/coder/websocket`, `github.com/creack/pty` et
`github.com/ebitengine/purego`, avec versions et sommes dans `go.mod`/`go.sum`.
