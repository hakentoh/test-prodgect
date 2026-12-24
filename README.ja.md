# rf4_server_simulator

[中文](README.md) · [English](README.en.md) · [Русский](README.ru.md) · [Français](README.fr.md) · [Português](README.pt.md)

**[OpenFisherCommunity](https://github.com/OpenFisherCommunity) が開発する Russian Fishing 4（RF4）用のローカルサーバーシミュレーターです。**

仕掛け作りから釣り場探し、大物とのファイト、カフェの注文まで楽しめます。進行状況は自分の PC に保存されます。ひとりで遊ぶことも、信頼できる LAN 内で友人と遊ぶこともできます。

[RF4 Hub をダウンロード](https://github.com/OpenFisherCommunity/RF4_HUB/releases/latest) · [単体サーバーの正式版](https://github.com/OpenFisherCommunity/rf4_server_simulator/releases/latest) · [プレビュー版を試す](https://github.com/OpenFisherCommunity/rf4_server_simulator/releases) · [クイックスタート](#クイックスタート) · [コミュニティ](#コミュニティ) · [ドキュメントセンター](docs/README.md)

> **RF4 4.0.25034** のクライアントはご自身でご用意ください。ゲーム本体は含まれません。プロジェクトは無料のオープンソースです。運営チームはサーバーやセット商品の販売、有料の導入代行を行わず、課金、寄付、スポンサーも受け付けていません。

## クイックスタート

| やりたいこと | 始め方 |
| --- | --- |
| Windows で遊ぶ・部屋を開く | RF4Hub.exe を開き、ゲームフォルダーと MOD なしのセーブデータを選択します。ひとりで遊ぶときはプレイを、信頼できる LAN で遊ぶときは部屋の作成を選びます。 |
| 友人のゲームに参加する | Hub で友達のゲームに参加する項目を選び、招待を貼り付けます。自分でサーバーを起動する必要はありません。 |
| Mod の有無でセーブデータを分ける | [RF4 Hub](https://github.com/OpenFisherCommunity/RF4_HUB/releases/latest) を使うと、サーバーの準備から各環境のコンポーネント、Mod、セーブデータの管理まで行えます。 |

新しいプレビュー版では、部屋の管理画面に管理者としてログインし、参加者ごとにアカウントを作成します。招待は本人だけに送ってください。10 分以内に 1 回だけ使えます。旧版では管理画面でアカウントを作成し、従来の招待とプレイヤーのログイン情報を使います。

### Windows 完全パッケージ

1. RF4Hub.exe を開き、ゲームフォルダーを選択して MOD なしの環境を作成し、プレイを開始します。
2. ホストは LAN サーバーを起動し、管理画面でプレイヤーのアカウントを作成して招待をコピーします。
3. Windows 完全パッケージの初期設定では `admin` / `admin123` を使います。[管理画面](http://127.0.0.1:9500/admin/)でプレイヤーごとにアカウントを作成します。管理者用とゲーム用のアカウントは別です。**LAN に公開する前に管理者の初期パスワードを変更し、`config.yaml` の互換用アカウントも変更または無効化してください。** [アカウントの管理](docs/registration-and-accounts.md)
4. RF4 Hub で友達のゲームに参加する項目を選択し、招待を貼り付けてプレイヤーアカウントでログインします。

**更新前にサーバーを停止し、バックアップを取ってください。** 旧フォルダーを残し、Hub に元のサーバー ZIP を読み込んで環境を作成します。外部サーバーを登録し、進行状況の移行を選びます。管理済みのデータは「セーブとバックアップ」で移行元と移行先を確認してください。進行状況を確認するまでバックアップを残し、`-wal` と `-shm` は手動で削除しないでください。プレビュー版はローカルサービスで検索し、テスト用のセーブを別に作成します。 [バックアップ](docs/deploy.md#数据) · [復元手順](https://github.com/OpenFisherCommunity/RF4_HUB/blob/main/docs/migration-from-ofcl.md)

## 現在すぐに遊べる内容

以下は現在の `main` ブランチで実装済みの主な遊びと機能です。正式版・プレビュー版の具体的な対応範囲は、それぞれのリリースノートを参照してください。

| 方向性 | 実装済みの遊びと機能 |
| --- | --- |
| **釣りと探索** | 浮き釣り、底釣り、ルアー、海釣りに関する一連の流れ。マップ移動、ボートのレンタル、複数ロッドと多針仕掛け。キャスト、アタリ、合わせ、ファイト、生簀へのキープとリリース。 |
| **魚探しと誘魚** | エサの嗜好、天候と昼夜による食いの変化、水深（レイヤー）と着水点の環境、魚群の分布、マキエと PVA、大物狙い、海図のソナーによる魚群。一部のルールは管理画面で有効化または調整が必要です。 |
| **タックルとクラフト** | 仕掛けの組み立てと分解、ルアーのフック交換、自作リーダーとマキエ、レシピテンプレートの保存。装備の積載量、耐久とファイトによる摩耗、工房での診断と修理。 |
| **成長とチャレンジ** | レベルの経験値、スキルと装備のボーナス、レベルアップのギフト、実績、資格クエストと一部のイベントクエスト、ハッピーアワー。 |
| **図鑑とコレクション** | 釣果の記録、レア魚の図鑑、水域のトロフィー、魚種ごとのマイルストーン表彰。カードのドロップ、カードアルバムの収集、カードの売却とラミネート報酬。 |
| **日常と取引** | ショップでの購入と返品、魚市場での売却、カフェの注文、食べ物と飲み物による状態回復、焚き火、加工、メールの添付品、自宅の倉庫と戦利品ボックス。 |
| **ゲーム内アシスタント** | 「魚検索アシスタント」で魚種、エサ、エリアの提案を確認できます。「タックルアシスタント」では満タン赤でも切れない保護やスタミナの読み上げを選べます。 |
| **ローカル管理** | ランチャーでサービスをまとめて起動・停止し、ログを確認してゲームを起動できます。Web の管理画面ではキャラクター、バックパック、スキル、ショップ、魚の食い、エサのルール、メールを管理できます。 |

具体的な仕様、切り替え、適用範囲については、[釣りの仕様](docs/gameplay.md)、[管理コンソール](docs/admin-console.md)、[ドキュメントセンター](docs/README.md) を参照してください。

## main ブランチの最近の変更

安定版にまだ含まれていない機能は[プレビュー版のリリース情報](https://github.com/OpenFisherCommunity/rf4_server_simulator/releases)で確認できます。

- **釣り場探し** · [魚種検索アシスタント](docs/fish-query-water.md)が水域データと釣果の記録に残る有効な着水地点を使って候補を絞ります。[生態系エディター](docs/ecology-editor.md)では魚群、活動する水深帯、好みの水深、固定ホットスポットを調整できます。
- **ファイトと釣具** · パイクの首振りやイワナ類が深場にとどまる動きなど、魚種ごとの違いが増えました。ロッドの破損判定にはブランクの摩耗が反映されます。管理者は工房の即時修理も有効にできます。
- **アカウント管理** · 既存のセーブデータへのログイン情報の紐付け、期限付きの利用停止、魚種や餌の多言語検索に対応しました。対応版の RF4 Hub では、プレイヤーが選んだゲーム地域をログイン時に復元できます。

一部の確率、生態系、経済の仕組みはローカルでの近似です。イベントクエストは一部のみ対応しています。他のクライアントバージョンは未検証です。

## コミュニティの水域と Mod

[OFCM](https://github.com/OpenFisherCommunity/OFCM) はオフライン用の Mod フレームワーク、開発者向け SDK、サーバー用のパッチを提供します。サーバー ZIP に含まれるのは RF4 Hub の互換ツールのみです。アプリ本体は別途ダウンロードしてください。独自の水域で遊ぶには、クライアントとサーバーの両方で **OFCM 0.9.0** に対応する必要があります。手動でビルドする際は[指定のサーバーリビジョン](https://github.com/OpenFisherCommunity/OFCM/blob/main/server/overlay/upstream.lock.json)を使ってください。

[RF4 Hub](https://github.com/OpenFisherCommunity/RF4_HUB) では[コミュニティ Mod](https://github.com/OpenFisherCommunity/OFCM/tree/main/community-mods) の依存関係と競合をインストール前に確認できます。ホストは[配置管理画面](https://github.com/OpenFisherCommunity/OFCM/blob/main/docs/PLACEMENTS.md)で追加魚種の釣り場や釣具を販売する店舗を選べます。信頼できる Mod をオフラインのシミュレーター環境でのみ使用してください。

## Docker またはソースコード開発

リポジトリのルートで、Compose を使ってサーバーを起動します：

```sh
docker compose -f docker/compose.yaml up -d --build --wait
```

Docker モードの管理画面は `http://127.0.0.1:8080/` で、クライアントは別途設定して起動する必要があります。対応プラットフォーム、セーブデータ、接続手順は [Docker Compose ガイド](docker/README.md) を参照してください。ほかに [Docker 単一コンテナ構成](DOCKER.md) もあり、どちらかを選べます。

リポジトリ直下の `开发启动服务端.cmd` と `开发打包服务端.cmd` は開発者向けです。Go **1.27.3+** が必要で、RF4 Hub launcher/join は含まれず、Release/Preview が生成する Windows 完全版の代わりにはなりません。自分でビルドし、設定して手動で起動する場合は、[デプロイガイド](docs/deploy.md) を参照してください。

## コミュニティ

| チャンネル | 入口 |
| --- | --- |
| **Discord** | [コミュニティページの Discord 招待リンク](https://github.com/OpenFisherCommunity/.github/blob/main/profile/README.md#community) |
| ゲームプレイの相談 | [GitHub Discussions](https://github.com/OpenFisherCommunity/rf4_server_simulator/discussions) |
| **QQ 交流グループ 4** | `1134665746` |
| **QQ 交流グループ 5** | `1135201674` |
| QQ 交流グループ 1 | `379233540`（リリースで満員と記載） |
| QQ 交流グループ 2 | `225460820`（リリースで満員と記載） |
| QQ 交流グループ 3 | `1128152596`（リリースで満員と記載） |
| 不具合と提案 | [GitHub Issues](https://github.com/OpenFisherCommunity/rf4_server_simulator/issues) |

QQ グループの情報は、プロジェクトのリリースで公表されている交流グループをそのまま使用しています。問題を報告する際は、リリースのバージョン、クライアントのバージョン、再現手順を書き、アカウント、トークン、個人のパスを削除したログやスクリーンショットを添えてください。

Pull Request による開発への参加、ドキュメントの改善、リグレッションテストの追加を歓迎します。送信の前に[コントリビューションガイド](CONTRIBUTING.md)をお読みください。開発の入口とリポジトリの取り決めは [CLAUDE.md](CLAUDE.md) を参照してください。コードを書き、テストに参加し、問題を報告し、修正の検証を手伝ってくださるすべての方に感謝します。

## ドキュメント案内

- **プレイ開始とデプロイ**：[デプロイガイド](docs/deploy.md) · [Docker Compose](docker/README.md) · [Docker 単一コンテナ](DOCKER.md)
- **遊びと管理**：[釣りの仕様](docs/gameplay.md) · [管理コンソール](docs/admin-console.md) · [カフェの注文](docs/cafe_orders.md)
- **開発と調査**：[アーキテクチャ概要](docs/architecture.md) · [仕様のコード索引](docs/mechanism-map.md) · [デバッグワークフロー](docs/debugging-workflow.md)
- **全目次**：[ドキュメントセンター](docs/README.md)

## Star History

本プロジェクトが役に立ったら、Star を付けていただくか、釣りとオープンソースが好きな方に共有していただけるとうれしいです。

<a href="https://www.star-history.com/#OpenFisherCommunity/rf4_server_simulator&amp;Date">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/svg?repos=OpenFisherCommunity/rf4_server_simulator&amp;type=Date&amp;theme=dark" />
    <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/svg?repos=OpenFisherCommunity/rf4_server_simulator&amp;type=Date&amp;theme=light" />
    <img alt="rf4_server_simulator の Star 増加グラフ（手描きスタイル）" src="https://api.star-history.com/svg?repos=OpenFisherCommunity/rf4_server_simulator&amp;type=Date&amp;theme=light" width="800" />
  </picture>
</a>

## ライセンスとプロジェクトの位置づけ

[MIT ライセンス](LICENSE) を採用しています。本プロジェクトはローカルでのプレイ、学習と研究、信頼できる LAN 内での交流を目的とし、私設サーバーの運営や商業サービスを目的としていません。ゲーム本体や無断のクライアント資産は提供しません。適用される法令、ゲームの利用規約、権利者の要請を守ってください。
