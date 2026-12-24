# rf4_server_simulator

[中文](README.md) · [English](README.en.md) · [Русский](README.ru.md) · [日本語](README.ja.md) · [Português](README.pt.md)

**Simulateur de serveur local pour Russian Fishing 4 (RF4), maintenu par [OpenFisherCommunity](https://github.com/OpenFisherCommunity).**

Préparez vos montages, trouvez un bon poste, capturez des poissons trophées et honorez les commandes du café. Votre progression reste sur votre ordinateur. Jouez en solo ou invitez vos amis sur un réseau local de confiance.

[Télécharger RF4 Hub](https://github.com/OpenFisherCommunity/RF4_HUB/releases/latest) · [Serveur autonome stable](https://github.com/OpenFisherCommunity/rf4_server_simulator/releases/latest) · [Essayer une version d'aperçu](https://github.com/OpenFisherCommunity/rf4_server_simulator/releases) · [Démarrage rapide](#démarrage-rapide) · [Communauté](#communauté) · [Documentation](docs/README.md)

> Vous devez disposer du client **RF4 4.0.25034**. Ce projet gratuit et open source ne fournit pas le jeu. L’équipe ne vend ni serveur, ni pack, ni service d’installation et n’accepte aucun paiement, don ou parrainage.

## Démarrage rapide

| Objectif | Par où commencer |
| --- | --- |
| Jouer ou héberger sous Windows | Ouvrez RF4Hub.exe et choisissez le dossier du jeu et une sauvegarde sans mods. Cliquez sur Jouer en solo ou sur Héberger une partie ou un serveur sur un réseau local de confiance. |
| Rejoindre un ami | Dans Hub, choisissez Rejoindre un ami et collez l’invitation. Aucun serveur local à lancer. |
| Séparer les parties avec et sans mods | [RF4 Hub](https://github.com/OpenFisherCommunity/RF4_HUB/releases/latest) prépare le serveur et gère les composants, les mods et les sauvegardes dans des environnements distincts. |

Dans la nouvelle préversion, connectez-vous comme administrateur dans Mon salon. Créez un compte par joueur et envoyez à chacun son invitation en privé. Elle est valable une seule fois pendant dix minutes. Sur les anciennes versions, créez les comptes dans le panneau d’administration et utilisez une invitation classique avec les identifiants du joueur.

### Archive Windows complète

1. Ouvrez RF4Hub.exe et sélectionnez le dossier du jeu. Créez un environnement sans mods et cliquez sur Jouer.
2. Pour héberger une partie en réseau local, démarrez le serveur LAN, créez les comptes joueurs et copiez l’invitation.
3. Pour la configuration locale initiale, utilisez `admin` / `admin123` dans l’archive Windows. Créez un compte par joueur dans le [panneau d’administration](http://127.0.0.1:9500/admin/). Les comptes d’administration et de jeu sont distincts. **Avant d’autoriser l’accès réseau, changez le mot de passe administrateur par défaut et modifiez ou désactivez le compte de compatibilité dans `config.yaml`.** [Gestion des comptes](docs/registration-and-accounts.md)
4. Dans RF4 Hub, choisissez Rejoindre un ami, collez son invitation et connectez-vous avec votre compte joueur.

**Avant toute mise à jour, arrêtez le serveur et faites une sauvegarde.** Conservez le dossier d’origine. Importez le ZIP original du serveur dans Hub et créez un environnement. Enregistrez le serveur externe et choisissez la migration de la progression. Pour une sauvegarde déjà gérée, utilisez la migration dans Sauvegardes et copies de secours. Vérifiez la source, la destination et la progression. Gardez la copie de secours et ne supprimez jamais `-wal` ou `-shm` à la main. Recherchez les préversions dans les services locaux et créez une partie de test séparée. [Sauvegardes](docs/deploy.md#数据) · [Restauration](https://github.com/OpenFisherCommunity/RF4_HUB/blob/main/docs/migration-from-ofcl.md)

## Ce que vous pouvez jouer dès maintenant

Voici les principales mécaniques et fonctionnalités déjà implémentées sur la branche `main`. La couverture exacte de chaque version stable ou d'aperçu est indiquée dans ses notes de version.

| Domaine | Mécaniques et fonctionnalités implémentées |
| --- | --- |
| **Pêche et exploration** | Les chaînes de pêche au flotteur, au fond, au leurre et en mer ; déplacements sur la carte, location de bateau, plusieurs cannes et montages multi-hameçons ; lancer, touches, ferrages, combats, mise en bourriche et remise à l'eau. |
| **Trouver et attirer les poissons** | Préférences d'appâts, conditions de touche selon la météo et le cycle jour/nuit, environnements de profondeur et de point de chute, répartition des poissons, amorce et PVA, chasse aux trophées, bancs de poissons au sonar sur les cartes marines. Certaines règles doivent être activées ou ajustées dans la console d'administration. |
| **Matériel et artisanat** | Montage et démontage des bas de ligne, changement des hameçons de leurre, fabrication de bas de ligne et d'amorces, sauvegarde de modèles de recettes ; charge d'équipement, durabilité, usure due aux combats, diagnostic et réparation à l'atelier. |
| **Progression et défis** | Expérience de niveau, bonus de compétence et d'équipement, cadeaux de niveau supérieur, succès, quêtes de qualification et certaines quêtes d'événement, heures de pointe. |
| **Collections et archives** | Records de captures, encyclopédie des poissons rares, trophées de plan d'eau, récompenses par jalon d'espèce ; cartes à collectionner, album de cartes, vente de cartes et récompenses de plastification. |
| **Vie quotidienne et commerce** | Achats et retours en boutique, vente au marché aux poissons, commandes du café, nourriture et boissons avec récupération d'état, feux de camp, transformation, pièces jointes des courriels, stockage de la maison et coffres de butin. |
| **Aides en jeu** | L'assistant de recherche de poissons indique les espèces, les appâts et les zones ; l'assistant de matériel permet de choisir la protection en zone rouge pleine ou l'annonce de l'endurance. |
| **Administration locale** | Le lanceur démarre et arrête les services, affiche les journaux et lance le jeu ; la console d'administration Web gère les personnages, l'inventaire, les compétences, la boutique, les touches et les règles d'appâts, ainsi que le courrier. |

Pour le détail des mécaniques, des interrupteurs et de la portée prise en charge, consultez [Mécaniques de pêche](docs/gameplay.md), [Console d'administration](docs/admin-console.md) et le [centre de documentation](docs/README.md).

## Nouveautés de la branche main

Consultez les [versions d’aperçu](https://github.com/OpenFisherCommunity/rf4_server_simulator/releases) pour connaître les changements qui ne figurent pas encore dans la version stable.

- **Localisation des poissons.** [L’assistant](docs/fish-query-water.md) tient compte des zones en eau et des lieux de capture vérifiés pour affiner ses conseils. [L’éditeur d’écosystème](docs/ecology-editor.md) permet de régler les populations, les plages de profondeur, la profondeur préférée et les points de concentration.
- **Combat et matériel.** Le comportement varie davantage selon l’espèce, du brochet qui secoue la tête à l’omble qui résiste en profondeur. L’usure du blank influe sur la casse de la canne. L’hôte peut activer la réparation instantanée à l’atelier.
- **Comptes et administration.** Les administrateurs peuvent associer un compte à une sauvegarde existante, appliquer une exclusion temporaire et rechercher poissons et appâts en plusieurs langues. Avec une version compatible d’RF4 Hub, le jeu retrouve la région choisie par le joueur.

Certaines probabilités et règles écologiques ou économiques sont des approximations locales. Les quêtes événementielles ne sont que partiellement couvertes. Les autres versions du client restent à vérifier.

## Plans d’eau et mods communautaires

[OFCM](https://github.com/OpenFisherCommunity/OFCM) fournit le cadre de développement de mods hors ligne, un SDK et un correctif serveur. Le ZIP serveur ne contient que les outils de compatibilité de RF4 Hub. Téléchargez l’application séparément. Les plans d’eau indépendants nécessitent en plus la prise en charge d’**OFCM 0.9.0** côté client et côté serveur. Pour une compilation manuelle, utilisez la [révision du serveur indiquée](https://github.com/OpenFisherCommunity/OFCM/blob/main/server/overlay/upstream.lock.json).

[RF4 Hub](https://github.com/OpenFisherCommunity/RF4_HUB) vérifie les dépendances et les conflits avant l’installation des [mods communautaires](https://github.com/OpenFisherCommunity/OFCM/tree/main/community-mods). L’hôte peut [choisir les zones de pêche et les magasins](https://github.com/OpenFisherCommunity/OFCM/blob/main/docs/PLACEMENTS.md) qui accueilleront les nouvelles espèces et le matériel. Utilisez uniquement des mods de confiance dans un environnement de simulation hors ligne.

## Docker ou développement depuis les sources

Depuis la racine du dépôt, démarrez le serveur avec Compose :

```sh
docker compose -f docker/compose.yaml up -d --build --wait
```

La console d'administration Docker est disponible à l'adresse `http://127.0.0.1:8080/`. Le client doit être configuré et démarré séparément. Voir le [guide Docker Compose](docker/README.md) pour les plateformes prises en charge, les sauvegardes et l'accès du client. Une [option mono-conteneur](DOCKER.md) est également disponible.

Les scripts `开发启动服务端.cmd` et `开发打包服务端.cmd` à la racine du dépôt sont réservés aux développeurs. Ils nécessitent Go **1.27.3+**, n'intègrent pas les outils RF4 Hub launcher/join et ne remplacent pas l'archive Windows complète produite par Release/Preview. Pour compiler, configurer et démarrer manuellement, lisez le [guide de déploiement](docs/deploy.md).

## Communauté

| Canal | Accès |
| --- | --- |
| **Discord** | [Invitation Discord sur la page de la communauté](https://github.com/OpenFisherCommunity/.github/blob/main/profile/README.md#community) |
| Discussions sur le jeu | [GitHub Discussions](https://github.com/OpenFisherCommunity/rf4_server_simulator/discussions) |
| **Groupe QQ 4** | `1134665746` |
| **Groupe QQ 5** | `1135201674` |
| Groupe QQ 1 | `379233540` (signalé comme complet dans les notes de version) |
| Groupe QQ 2 | `225460820` (signalé comme complet dans les notes de version) |
| Groupe QQ 3 | `1128152596` (signalé comme complet dans les notes de version) |
| Bogues et suggestions | [GitHub Issues](https://github.com/OpenFisherCommunity/rf4_server_simulator/issues) |

Les informations sur les groupes QQ proviennent des annonces de version du projet. Pour signaler un problème, indiquez la version du projet, la version du client et les étapes de reproduction, et joignez les journaux ou captures d'écran après avoir retiré les identifiants de compte, les jetons et les chemins personnels.

Les Pull Requests sont les bienvenues pour le code, la documentation et la couverture de tests. Lisez d'abord le [guide de contribution](CONTRIBUTING.md) ; les points d'entrée de développement et les conventions du dépôt sont décrits dans [CLAUDE.md](CLAUDE.md). Merci à toutes les personnes qui envoient du code, participent aux tests, signalent des problèmes et aident à vérifier les corrections.

## Documentation

- **Jouer et déployer** : [Guide de déploiement](docs/deploy.md) · [Docker Compose](docker/README.md) · [Docker mono-conteneur](DOCKER.md)
- **Jeu et administration** : [Mécaniques de pêche](docs/gameplay.md) · [Console d'administration](docs/admin-console.md) · [Commandes du café](docs/cafe_orders.md)
- **Développement et diagnostic** : [Architecture](docs/architecture.md) · [Index des mécaniques](docs/mechanism-map.md) · [Flux de débogage](docs/debugging-workflow.md)
- **Index complet** : [Centre de documentation](docs/README.md)

## Star History

Si le projet vous est utile, pensez à lui donner une Star ou à le partager avec des personnes qui aiment la pêche et l'open source.

<a href="https://www.star-history.com/#OpenFisherCommunity/rf4_server_simulator&amp;Date">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/svg?repos=OpenFisherCommunity/rf4_server_simulator&amp;type=Date&amp;theme=dark" />
    <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/svg?repos=OpenFisherCommunity/rf4_server_simulator&amp;type=Date&amp;theme=light" />
    <img alt="Courbe de croissance des Stars de rf4_server_simulator (style dessiné à la main)" src="https://api.star-history.com/svg?repos=OpenFisherCommunity/rf4_server_simulator&amp;type=Date&amp;theme=light" width="800" />
  </picture>
</a>

## Licence et portée du projet

Distribué sous [licence MIT](LICENSE). Ce projet est destiné au jeu local, à l'apprentissage, à la recherche et aux échanges sur un réseau local de confiance ; il ne vise ni l'exploitation d'un serveur privé ni un service commercial, et ne fournit ni le jeu ni des ressources de client non autorisées. Respectez les lois applicables, les conditions d'utilisation du jeu et les exigences des ayants droit.
