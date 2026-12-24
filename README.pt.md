# rf4_server_simulator

[中文](README.md) · [English](README.en.md) · [Русский](README.ru.md) · [日本語](README.ja.md) · [Français](README.fr.md)

**Um simulador de servidor local para Russian Fishing 4 (RF4), mantido pela [OpenFisherCommunity](https://github.com/OpenFisherCommunity).**

Monte as varas, ache um ponto, fisgue um troféu e cumpra os pedidos do café. O progresso fica no seu computador. Jogue sozinho ou hospede uma sessão para amigos numa rede local confiável.

[Baixar o RF4 Hub](https://github.com/OpenFisherCommunity/RF4_HUB/releases/latest) · [Versão estável do servidor](https://github.com/OpenFisherCommunity/rf4_server_simulator/releases/latest) · [Experimentar uma prévia](https://github.com/OpenFisherCommunity/rf4_server_simulator/releases) · [Início rápido](#início-rápido) · [Comunidade](#comunidade) · [Site da documentação](https://openfishercommunity.github.io/rf4_server_simulator/) · [Documentação](docs/README.md)

> Traga o cliente **RF4 4.0.25034**. Este projeto gratuito e de código aberto não distribui o jogo. Os mantenedores não vendem servidores, pacotes ou instalação e não aceitam pagamento, doação ou patrocínio.

## Início rápido

| Objetivo | Por onde começar |
| --- | --- |
| Jogar ou hospedar no Windows | Abra o RF4Hub.exe, escolha a pasta do jogo e um save original. Use Jogar para solo ou Hospedar um jogo ou servidor numa rede local confiável. |
| Entrar com um amigo | Abra o Hub, escolha Entrar com um amigo e cole o convite. Não é preciso ter um servidor local. |
| Separar saves originais e com mods | O [RF4 Hub](https://github.com/OpenFisherCommunity/RF4_HUB/releases/latest) prepara o servidor e gerencia componentes, mods e saves em ambientes separados. |

Na prévia nova, entre como administrador em Meu quarto. Crie uma conta de jogador para cada amigo e envie cada convite em particular. O convite vale uma vez, em até dez minutos. Nas versões antigas, crie as contas no painel e use um convite legado com o login do jogador.

### Pacote Windows

1. Abra o RF4Hub.exe e escolha a pasta do jogo. Crie um ambiente original e use Jogar.
2. Para hospedar na rede local, inicie uma sessão LAN nesse ambiente, crie as contas no painel e copie o convite.
3. O pacote Windows começa com `admin` / `admin123` para a configuração local. Crie uma conta de jogador para cada pessoa no [painel](http://127.0.0.1:9500/admin/). Contas de admin e de jogador são separadas. **Antes de liberar o acesso pela rede local, troque a senha padrão do admin e troque ou desligue o login de compatibilidade em `config.yaml`.** [Guia de contas](docs/registration-and-accounts.md)
4. Abra o RF4 Hub, escolha Entrar com um amigo, cole o convite do anfitrião e entre com a conta de jogador.

No painel, o seletor de idioma inclui **Português**. O cliente oficial já traz a interface em português do Brasil; o chat do servidor segue `gateway.region` ou `gateway.language`.

**Pare o servidor e faça backup dos arquivos antes de atualizar.** Guarde a pasta antiga. Importe o ZIP original do servidor no Hub e crie um ambiente. Registre um servidor externo e escolha Migrar progresso. Para saves gerenciados ou backups, use Migração de save em Saves e backups. Confira origem, destino e progresso. Guarde o backup e nunca apague `-wal` ou `-shm` na mão. Nas prévias, procure releases de prévia em Serviços locais e use um save de teste separado. [Dados e backups](docs/deploy.md#数据) · [Guia de recuperação](https://github.com/OpenFisherCommunity/RF4_HUB/blob/main/docs/migration-from-ofcl.md)

## O que já dá para jogar

A lista abaixo é a jogabilidade e as funções já implementadas no ramo `main`. O alcance exato de cada versão estável ou de prévia está nas notas da release.

| Área | Jogabilidade e funções implementadas |
| --- | --- |
| **Pesca e exploração** | Fluxos de boia, fundo, isca artificial e pesca no mar; viagem no mapa, aluguel de barco, várias varas e conjuntos com vários anzóis; arremesso, mordida, fisgada, briga, viveiro e soltura. |
| **Achar e atrair peixe** | Preferência de isca, clima e dia/noite, profundidade e ponto, distribuição dos peixes, ceva e PVA, caça a troféus e cardumes no sonar do mapa marítimo. Algumas regras precisam ser ligadas ou ajustadas no painel. |
| **Equipamento e artesanato** | Montar e desmontar conjuntos, trocar anzol da isca artificial, fabricar líder e ceva, salvar modelos de receita, carga, durabilidade, desgaste na briga, diagnóstico e reparo na oficina. |
| **Progressão e desafios** | Experiência, habilidades e bônus de equipamento, presentes de nível, conquistas, missões de qualificação, algumas missões de evento e hora feliz. |
| **Coleção e recordes** | Recordes de captura, coleção de peixes raros, troféus do lago, prêmios de marco da espécie, queda de cartas, álbum, venda e plastificação. |
| **Dia a dia e comércio** | Compra e devolução na loja, venda de peixe, pedidos do café, comida e bebida com recuperação de status, fogueira, processamento, anexos de correio, depósito da casa e caixas de presente. |
| **Ajudantes no jogo** | O localizador de peixes sugere espécie, isca e área; o assistente de equipamento pode ligar a proteção contra quebra ou avisar a stamina. |
| **Administração local** | O launcher inicia e para os serviços, mostra logs e abre o jogo; o painel web gerencia personagens, inventário, habilidades, lojas, regras de mordida e isca, e correio. |

Para mecânicas, interruptores e alcance, veja [mecânicas de pesca](docs/gameplay.md), [console de administração](docs/admin-console.md) e o [índice da documentação](docs/README.md).

## Mudanças recentes no main

Veja as [notas das prévias](https://github.com/OpenFisherCommunity/rf4_server_simulator/releases) para o que ainda não chegou a uma versão estável.

- **Achar peixe.** O [ajudante no jogo](docs/fish-query-water.md) usa marcas de água e locais de captura conferidos para estreitar as áreas sugeridas. O anfitrião pode editar cardumes, faixas de profundidade, profundidade preferida e pontos quentes fixos no [editor de ecologia](docs/ecology-editor.md).
- **Briga e equipamento.** As espécies têm padrões de briga mais distintos, inclusive o sacudir de cabeça do lúcio e o fundo da truta. O desgaste do blank entra na quebra da vara. O anfitrião pode ligar o reparo instantâneo na oficina.
- **Contas e administração.** O admin pode ligar login a saves existentes, definir banimento temporário e buscar espécies e iscas em vários idiomas. Versões compatíveis do RF4 Hub restauram a região de jogo escolhida por cada jogador.

Algumas probabilidades e regras de ecologia e economia são aproximações locais. As missões de evento só têm suporte parcial. Outras versões de cliente não foram verificadas.

## Águas da comunidade e mods

O [OFCM](https://github.com/OpenFisherCommunity/OFCM) traz o framework de mods offline, o SDK de autoria e o overlay do servidor. O ZIP do servidor inclui só as ferramentas de compatibilidade. Baixe o aplicativo RF4 Hub à parte. Águas independentes também pedem suporte **OFCM 0.9.0** no cliente e no servidor. Para um build manual, use a [revisão fixada do servidor](https://github.com/OpenFisherCommunity/OFCM/blob/main/server/overlay/upstream.lock.json).

O [RF4 Hub](https://github.com/OpenFisherCommunity/RF4_HUB) confere dependências e conflitos antes de instalar [mods da comunidade](https://github.com/OpenFisherCommunity/OFCM/tree/main/community-mods). O anfitrião pode [atribuir peixes extras a zonas e equipamento a lojas](https://github.com/OpenFisherCommunity/OFCM/blob/main/docs/PLACEMENTS.md). Use só mods confiáveis em ambientes offline do simulador.

## Docker ou desenvolvimento a partir do código

Na raiz do repositório, suba o servidor com Compose:

```sh
docker compose -f docker/compose.yaml up -d --build --wait
```

O painel no Docker fica em `http://127.0.0.1:8080/`. Configure e inicie o cliente à parte. Veja o [guia do Docker Compose](docker/README.md) para requisitos de plataforma, saves e acesso do cliente. Também existe a [opção de um único container](DOCKER.md).

Os scripts `开发启动服务端.cmd` e `开发打包服务端.cmd` são ferramentas de desenvolvimento. Pedem Go **1.27.3+**, não incluem o launcher/join do RF4 Hub e não substituem o pacote Windows da Release/Preview. Para compilar, configurar e iniciar na mão, leia o [guia de implantação](docs/deploy.md).

## Comunidade

| Canal | Entrada |
| --- | --- |
| **Discord** | [Convite do Discord no perfil da comunidade](https://github.com/OpenFisherCommunity/.github/blob/main/profile/README.md#community) |
| Discussões de jogabilidade | [GitHub Discussions](https://github.com/OpenFisherCommunity/rf4_server_simulator/discussions) |
| **Grupo QQ 4** | `1134665746` |
| **Grupo QQ 5** | `1135201674` |
| Grupo QQ 1 | `379233540` (marcado como cheio nas notas) |
| Grupo QQ 2 | `225460820` (marcado como cheio nas notas) |
| Grupo QQ 3 | `1128152596` (marcado como cheio nas notas) |
| Bugs e sugestões | [GitHub Issues](https://github.com/OpenFisherCommunity/rf4_server_simulator/issues) |

As informações dos grupos QQ vêm dos anúncios de release do projeto. Ao relatar um problema, inclua a versão da release, a versão do cliente, os passos para reproduzir e logs ou capturas sem IDs de conta, tokens e caminhos pessoais.

Pull requests de código, documentação e cobertura de regressão são bem-vindos. Leia o [guia de contribuição](CONTRIBUTING.md); as convenções do repositório estão em [CLAUDE.md](CLAUDE.md).

## Documentação

- **Jogar e implantar**: [Guia de implantação](docs/deploy.md) · [Docker Compose](docker/README.md) · [Docker em um container](DOCKER.md)
- **Jogabilidade e administração**: [Mecânicas de pesca](docs/gameplay.md) · [Console de administração](docs/admin-console.md) · [Pedidos do café](docs/cafe_orders.md)
- **Desenvolvimento e depuração**: [Arquitetura](docs/architecture.md) · [Mapa de mecanismos](docs/mechanism-map.md) · [Fluxo de depuração](docs/debugging-workflow.md)
- **Índice completo**: [Central de documentação](docs/README.md)

## Histórico de estrelas

Se este projeto ajudar, considere dar uma estrela ou compartilhá-lo com quem gosta de pesca e código aberto.

<a href="https://www.star-history.com/#OpenFisherCommunity/rf4_server_simulator&amp;Date">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/svg?repos=OpenFisherCommunity/rf4_server_simulator&amp;type=Date&amp;theme=dark" />
    <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/svg?repos=OpenFisherCommunity/rf4_server_simulator&amp;type=Date&amp;theme=light" />
    <img alt="Gráfico de histórico de estrelas de rf4_server_simulator" src="https://api.star-history.com/svg?repos=OpenFisherCommunity/rf4_server_simulator&amp;type=Date&amp;theme=light" width="800" />
  </picture>
</a>

## Licença e alcance do projeto

Licença [MIT](LICENSE). O projeto é para jogo local, estudo, pesquisa e colaboração em rede local confiável. Não se destina a servidor privado ou serviço comercial e não fornece o cliente nem assets não autorizados. Siga as leis aplicáveis, os termos do jogo e os requisitos dos titulares dos direitos.
