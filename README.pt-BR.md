# macsweep

**Descubra o que está ocupando o disco do seu Mac e limpe só o que é seguro limpar.**

[Read in English](README.md)

O macOS joga dezenas de gigabytes numa barra opaca chamada "Dados do Sistema". Para quem
desenvolve, quase tudo ali é lixo que se recria sozinho: o disco virtual do Docker, stores
de gerenciadores de pacotes, builds `.next`, navegadores antigos do Playwright, caches de
apps Electron. Os limpadores pagos resolvem, mas são caixas-pretas, e numa máquina com
`.env` de clientes e chaves SSH "confia na gente" não basta.

O macsweep é um binário único, pequeno e auditável. Mede cada esconderijo conhecido,
explica cada um em português claro e só apaga através de um guarda que recusa qualquer
coisa parecida com segredo ou código-fonte.

> Na máquina do autor, a primeira execução levou o disco de **2,4 GB livres (99% cheio)
> para 28,9 GB livres**, sem encostar em nenhum arquivo de projeto.

| Revise antes de apagar | Toda limpeza é confirmada |
|---|---|
| ![Detalhe de uma regra](docs/rule-detail.png) | ![Diálogo de confirmação](docs/confirm-dialog.png) |

## Instalar

```sh
go install github.com/BenitoPedro13/macsweep/cmd/macsweep@latest
```

Ou baixe o binário pronto em [Releases](https://github.com/BenitoPedro13/macsweep/releases):

```sh
# Apple silicon; para Mac Intel use darwin_amd64
curl -L https://github.com/BenitoPedro13/macsweep/releases/latest/download/macsweep_darwin_arm64.tar.gz | tar xz
sudo mv macsweep /usr/local/bin/
```

Os binários não são notarizados pela Apple. Se baixar pelo navegador, rode
`xattr -d com.apple.quarantine /usr/local/bin/macsweep`.

## Usar

```sh
macsweep                 # resumo do disco
macsweep serve           # abre a interface em http://127.0.0.1:7777
macsweep scan            # mede todas as regras no terminal
macsweep clean npm-cache pnpm-cache          # mostra o plano (não apaga nada)
macsweep clean npm-cache pnpm-cache --yes    # executa
macsweep tree ~/Library  # tamanho de cada item de uma pasta
macsweep rules           # lista de regras e quais rodam no automático
macsweep version
```

### Limpeza automática

```sh
macsweep schedule install --weekday 0 --hour 11   # todo domingo às 11h
macsweep schedule status
macsweep schedule uninstall
```

O agendamento roda `macsweep auto`, que limpa **apenas regras marcadas como seguras**
e listadas em `autoRules`, e depois mostra uma notificação com o espaço liberado
(e um aviso se o disco continuar quase cheio). O log fica em `~/Library/Logs/macsweep/auto.log`.

## Regras

| Risco | O que significa |
|---|---|
| **seguro** | Se recria sozinho (caches, downloads de gerenciadores de pacotes). Nada seu se perde. |
| **revisar** | Provavelmente sem uso, mas confira: `node_modules` de projetos parados, pastas `.next`, versões antigas do Node, downloads antigos, arquivos enormes. |
| **info** | Só explica o espaço: Docker.raw, snapshots do APFS, pastas de ferramentas de IA. Nunca é limpo. |

Docker, pnpm store, Homebrew, Go e simuladores são limpos pelos **comandos oficiais
de cada ferramenta** (`docker builder prune`, `pnpm store prune`, `brew cleanup`…),
nunca apagando os arquivos internos delas na mão. Volumes do Docker nunca são apagados.

## Proteções

Todo delete passa por `internal/safety` (coberto por testes):

- Só dentro da sua home; nunca a própria home nem pastas-raiz (`Documents`, `Library`, `Library/Caches`…).
- Intocáveis: `~/.ssh`, `~/.gnupg`, `~/.aws`, `~/.config`, `~/.kube`, `~/.docker`, `~/.npmrc`,
  `~/.claude`, `~/.codex`, `~/.cursor`, Keychains, Preferences, iCloud, Mail, Messages… e
  qualquer pasta que **contenha** um desses.
- Dentro das pastas de projeto, só `node_modules` e pastas de build (`.next`, `.turbo`, `target` com `Cargo.toml`…) podem ser apagadas.
- Antes de um delete permanente, a pasta é varrida: se tiver `.env*`, `*.pem`, `*.key`, `id_rsa*`,
  `credentials*`, `npmrc` ou um repositório `.git`, ela é **recusada**.
- Links simbólicos nunca são seguidos nem apagados.
- Downloads, arquivos grandes e backups de iPhone vão para o **Lixo**, não são apagados.
- A interface web escuta só em `127.0.0.1`, confere o cabeçalho `Host` e exige um token gerado a cada execução para limpar.
- Toda ação fica registrada em `~/Library/Logs/macsweep/actions.jsonl`.

## Configuração

`macsweep config` cria `~/.config/macsweep/config.json`:

```json
{
  "projectRoots": ["Documents", "Desktop", "Developer", "code", "projects", "dev", "src"],
  "staleDays": 30,
  "downloadsDays": 90,
  "downloadsMinMB": 50,
  "largeFileMB": 1024,
  "autoRules": ["pnpm-store", "pnpm-cache", "npm-cache", "homebrew", "go-build-cache",
                "playwright-old", "xcode-derived-data", "simulators-unavailable",
                "docker-build-cache", "user-logs"],
  "lowDiskGB": 15,
  "extraProtected": [],
  "port": 7777
}
```

Use `extraProtected` para blindar qualquer pasta extra (caminho absoluto ou relativo à home).

## Sobre "Dados do Sistema"

O que o macOS chama de "Dados do Sistema" é, na maior parte, o que aparece aqui:
o Docker.raw, caches em `~/Library`, stores de gerenciadores de pacotes e **snapshots
locais do APFS**. Os snapshots `com.apple.os.update` são de atualizações do macOS e
somem depois que a atualização termina (reiniciar ajuda). O macOS não expõe o tamanho
deles, então a diferença entre "usado" e o que o macsweep mede costuma estar ali.

Para ver tudo, inclusive o Lixo e pastas protegidas, dê **Acesso Total ao Disco** ao
app do terminal (Ajustes do Sistema › Privacidade e Segurança).

## Limitações conhecidas

- **Clones APFS**: o pnpm no macOS copia pacotes como clones, que compartilham blocos
  com a store. Os tamanhos de `node_modules` e da store se sobrepõem, e quanto o
  `pnpm store prune` libera só se sabe depois de rodar (aparece como `?`).
- O Docker.raw encolhe alguns minutos depois de limpar, não na hora.
- As regras de Docker só funcionam com o Docker Desktop aberto.

## Licença

[MIT](LICENSE)

## Desenvolvimento

```sh
go test ./...
go run ./cmd/macsweep serve
```

```
cmd/macsweep        CLI
internal/fsize      medição real (blocos alocados, hard links contados uma vez)
internal/rules      onde procurar e como limpar cada coisa
internal/safety     o guarda: o que nunca pode ser apagado
internal/clean      executa a ação, registra no log
internal/schedule   agente do launchd
internal/web        servidor local + UI (HTML/CSS/JS embutidos no binário)
```
