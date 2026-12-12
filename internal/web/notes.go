package web

import (
	"path/filepath"
	"strings"
)

// Plain-language notes for folders people find in the disk explorer and do
// not recognise. Keys are relative to home ("~") or absolute.
var notesByPath = map[string]string{
	"~/Library":                              "Dados e configurações dos apps. Os itens grandes costumam ser Containers (Docker), pnpm e Caches.",
	"~/Library/Caches":                       "Caches de apps: seguro limpar pela regra \"Caches de aplicativos\".",
	"~/Library/Containers":                   "Dados de apps da App Store e de apps em sandbox. O Docker Desktop guarda o disco virtual dele aqui.",
	"~/Library/Containers/com.docker.docker": "Docker Desktop. O Docker.raw fica aqui; limpe pelas regras de Docker.",
	"~/Library/pnpm":                         "Store global do pnpm: limpe pela regra \"Store do pnpm\".",
	"~/Library/Application Support":          "Dados de apps (configurações, bancos locais, sessões). Os caches dentro são limpos pela regra de Electron.",
	"~/Library/Group Containers":             "Dados compartilhados entre apps (Office, WhatsApp, Notas, Mensagens…).",
	"~/Library/Developer":                    "Xcode, simuladores e símbolos de dispositivos.",
	"~/Library/Mobile Documents":             "iCloud Drive.",
	"~/Library/Mail":                         "Mail: mensagens e anexos baixados.",
	"~/Library/Messages":                     "Mensagens: histórico e anexos.",
	"~/Library/Logs":                         "Logs de apps.",
	"~/.Trash":                               "Lixo.",
	"~/.npm":                                 "Cache do npm: seguro limpar pela regra \"Cache do npm\".",
	"~/.cache":                               "Caches de ferramentas de linha de comando.",
	"~/.nvm":                                 "Versões do Node instaladas pelo nvm.",
	"~/go":                                   "Módulos e binários do Go.",
	"~/.claude":                              "Claude Code: configuração e memória (protegido).",
	"~/.local":                               "Binários e dados de CLIs instaladas pelo usuário (protegido).",
	"~/.config":                              "Configurações de CLIs, muitas com tokens (protegido).",
	"~/.ssh":                                 "Chaves SSH (protegido).",
	"~/.aws":                                 "Credenciais da AWS (protegido).",
	"~/Documents":                            "Seus documentos e projetos.",
	"~/Downloads":                            "Downloads. A regra \"Downloads antigos\" lista o que está parado há meses.",
	"~/Desktop":                              "Mesa.",
	"/System/Volumes/Data/Users":             "Pastas pessoais de cada usuário (a sua está aqui).",
	"/System/Volumes/Data/Applications":      "Apps instalados.",
	"/System/Volumes/Data/Library":           "Dados compartilhados por todos os usuários (drivers, fontes, suporte de apps).",
	"/System/Volumes/Data/private":           "Arquivos do sistema: memória virtual, temporários, bancos do macOS.",
	"/System/Volumes/Data/private/var/vm":    "Memória virtual (swap) e imagem de hibernação: gerenciado pelo macOS.",
	"/System/Volumes/Data/private/var/folders": "Arquivos temporários e caches do sistema: o macOS limpa sozinho.",
	"/System/Volumes/Data/opt/homebrew":        "Homebrew e tudo que ele instalou.",
	"/System/Volumes/Data/usr":                 "Ferramentas instaladas fora do Homebrew (/usr/local).",
}

var notesByName = map[string]string{
	"node_modules": "Dependências do projeto: voltam com pnpm install.",
	".next":        "Build do Next.js: recriado no próximo dev/build.",
	".turbo":       "Cache do Turborepo: recriado no próximo build.",
	".git":         "Histórico do repositório git.",
	"Docker.raw":   "Disco virtual do Docker: limpe pelas regras de Docker, não apague o arquivo.",
	"DerivedData":  "Builds intermediários do Xcode: seguro limpar.",
	".DS_Store":    "Metadados do Finder.",
	"CachedData":   "Cache de app Electron: seguro limpar.",
	"Cache":        "Cache: normalmente seguro limpar com o app fechado.",
	"Code Cache":   "Cache de app Electron: seguro limpar.",
	"GPUCache":     "Cache de app Electron: seguro limpar.",
}

var toolNote = "Pasta de ferramenta de IA/CLI: pode ir para o Lixo se você não usa mais."

func noteFor(home, p string) string {
	key := p
	if p == home || strings.HasPrefix(p, home+"/") {
		key = "~" + strings.TrimPrefix(p, home)
	}
	if n, ok := notesByPath[key]; ok {
		return n
	}
	if strings.HasPrefix(key, "~/") && strings.Count(key, "/") == 1 {
		switch key {
		case "~/.jcode", "~/.codex", "~/.cursor", "~/.gemini", "~/.opencode", "~/.rustup", "~/.cargo", "~/.bun", "~/.ollama":
			return toolNote
		}
	}
	return notesByName[filepath.Base(p)]
}

// canonical maps the Data-volume spelling of a home path back to /Users/…,
// so the safety guard recognises it when browsing from "Volume inteiro".
func canonical(p string) string {
	if strings.HasPrefix(p, "/System/Volumes/Data/Users/") {
		return strings.TrimPrefix(p, "/System/Volumes/Data")
	}
	return p
}
