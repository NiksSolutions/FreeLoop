# Agents en profielen

Kiezen welke agent een sessie uitvoert, erbij aanmelden en de instelling als profiel bewaren.

## Ingebouwde en externe agents

| Agent | Wat het is |
| --- | --- |
| Ingebouwd | De eigen agent van Freeloop. Hij draait op een toegevoegde aanbieder en gebruikt de hulpprogramma's van Freeloop: bestanden lezen en bewerken, opdrachten uitvoeren en zoeken. |
| Extern | Een apart programma dat Freeloop start, zoals Claude Code, Codex CLI, Copilot CLI, Gemini CLI, OpenCode, goose of Cortex Code. Het brengt eigen modeltoegang mee en gebruikt de ingestelde aanbieders dus niet. |

Freeloop geeft een externe agent nooit de sleutels van de aanbieders of een aanmelding bij de leverancier. Als een agent niet kan starten, zegt het formulier voor een nieuwe sessie waarom.

> Bij de ingebouwde agent beslist het beleid over elke bestandswijziging en elke opdracht. Een externe agent voert zijn eigen hulpprogramma's uit in zijn eigen proces, en alleen waar hij naar vraagt bereikt Freeloop; voor de rest gelden de weigerregels niet. Voor een agent die niet wordt vertrouwd is een Docker-omgeving de aangewezen keuze.

## Aanmelden bij een externe agent

Een agent met een abonnement, zoals Claude Code, meldt zich aan via zijn eigen programma, in een terminal. Freeloop start het ongewijzigde programma en leest, bewaart of stuurt die aanmelding nooit door.

De meeste van deze agents draaien op Node.js. Ontbreekt het in het login-PATH, of is het te oud voor een agent, dan biedt de kaart van die agent **Node.js installeren** aan: Freeloop downloadt de officiële build van nodejs.org, houdt die alleen als het de build is die Freeloop kent, en laat die agents erop draaien. Verder gebruikt niets op de computer hem, en Instellingen → Aanbieders verwijdert hem weer. Meldt een agent dat hij niet is aangemeld, dan toont de sessie **Aanmelden**, dat de eigen aanmelding van de agent in een terminaltabblad uitvoert. In een Docker-omgeving meldt de agent zich aan in de container van de sessie, één keer per sessie.

**Instellingen → Aanbieders** en het formulier voor een nieuwe sessie tonen wat elke agent nodig heeft:

| Agent | Wat hij nodig heeft |
| --- | --- |
| Claude Code | Eén keer op **Aanmelden** klikken, in het tabblad **Terminal** van de sessie of in de sessie als hij erom vraagt. In een project dat niet wordt vertrouwd volgt hij de eigen instellingen in `~/.claude` en laat hij die van het project buiten beschouwing: de `CLAUDE.md`, `.mcp.json`, hooks en skills ervan. |
| Codex CLI | Eén keer op **Aanmelden** klikken, in het tabblad **Terminal** van de sessie of in de sessie als hij erom vraagt, of `CODEX_API_KEY` of `OPENAI_API_KEY` toevoegen als geheim van de omgeving van de sessie. In een project dat niet wordt vertrouwd start hij niet zolang het project instellingen voor hem heeft (`config.toml`, `rules` of `agents` in `.codex`), omdat hij daar zonder te vragen naar zou handelen. |
| Copilot CLI | Een Copilot-abonnement, een eigen of een dat een organisatie verstrekt. Eén keer op **Aanmelden** klikken, in het tabblad **Terminal** van de sessie of in de sessie als hij erom vraagt. Elk bericht verbruikt premium requests van het abonnement, en het Copilot-beleid van de organisatie moet Copilot CLI toestaan. In een project dat niet wordt vertrouwd start het niet zolang het project, of de Git-repository waarin het ligt, hooks ervoor heeft (`.github/hooks`, of hooks in `.github/copilot/settings.json` of `.claude/settings.json`), omdat het die zonder te vragen zou uitvoeren. |
| OpenCode | In het tabblad **Terminal** van de sessie op **Aanmelden** klikken om een provider toe te voegen, of de API-key ervan toevoegen als geheim van de omgeving. Zonder een van beide gebruikt het de gehoste gratis modellen van OpenCode, zodat prompts en code daarheen gaan. Het start hier geen subagents, omdat wat die vragen niemand zou bereiken. In een project dat niet wordt vertrouwd start het niet zolang het project, of de Git-repository waarin het ligt, instellingen ervoor heeft (`opencode.json`, of plug-ins, tools, agents, modi of opdrachten in `.opencode`), omdat het daar zonder te vragen naar zou handelen. |
| goose | Installeren en daarna `goose configure` uitvoeren. Met `gemini-cli`, `cursor-agent`, `pi-acp` of `codex` als aanbieder start het niet, omdat goose die agents uitvoert zonder dat iemand iets wordt gevraagd. In een project dat niet wordt vertrouwd start het niet zolang het project plug-ins ervoor heeft (in `.agents/plugins`), omdat het de hooks en programma's daarvan zonder te vragen zou uitvoeren. |
| Gemini CLI | Een API-key als `GEMINI_API_KEY` toevoegen aan de geheimen van de omgeving. Er geen Google-aanmelding mee gebruiken. |
| Cortex Code | De agent van Snowflake. Installeren met het installatieprogramma van Snowflake, daarna eenmaal `cortex` uitvoeren en een Snowflake-verbinding kiezen, aangemeld via de browser of met een programmatic access token. Hij rekent AI-credits af bij dat Snowflake-account en voert daar SQL uit met de rol van de verbinding. In een project dat niet wordt vertrouwd start hij niet zolang het project hooks voor hem heeft (in de instellingen in `.cortex/` of `.claude/`), omdat hij die zonder te vragen zou uitvoeren. |

Daarna de agent in de startgids kiezen met zijn knop, bijvoorbeeld **Claude Code gebruiken**; dat maakt hem ook de standaard voor nieuwe sessies. Of bij het starten van een sessie zijn profiel kiezen.

## Een profiel maken

Een profiel is een bewaarde keuze voor hoe een sessie draait, opgeslagen als YAML-bestand in de map `profiles/` van de gegevensmap van de app. Het ingebouwde profiel Default is de ingebouwde agent met alle hulpprogramma's.

![De pagina Profielen](profiles)

Via **Instellingen → Profielen** voor **Nieuw profiel** kiezen, of voor **Bewerken** bij een bestaand profiel. In te stellen zijn:

- Agent: de ingebouwde of een externe.
- Aanbieder, Model en een reservemodel, voor de ingebouwde agent.
- Toestemmingsmodus, Inspanning, Token-optimalisator en Maximaal aantal modelaanroepen per bericht.
- Systeemprompt, toegevoegd aan die van de ingebouwde agent.
- Aan te bieden hulpprogramma's, vaardigheden en MCP-servers.
- Of de `AGENTS.md` of `CLAUDE.md` van het project wordt gelezen.
- Slash-opdrachten: een naam en een voorbereide prompt. Ze werken met elke agent, naast diens eigen opdrachten; bij dezelfde naam geldt de opdracht van het profiel.

Regels en hooks staan in de YAML. Om die te bewerken **YAML** kiezen.

> Een hook kan een aanroep van een hulpprogramma tegenhouden. Goedkeuren kan hij er geen.

## Profielen kiezen en wisselen

- Nieuwe sessies gebruiken het standaardprofiel, tenzij in het formulier voor een nieuwe sessie een ander wordt gekozen.
- De standaard is te wijzigen in **Instellingen → Sessies**, bij Profiel.
- Om de ingebouwde standaard te vervangen: bij Default voor Bewerken kiezen en opslaan. **Herstellen** brengt de ingebouwde terug.

Een sessie houdt haar agent. Om verder te gaan met een andere: **Meer acties** openen en onder **Verdergaan met** een profiel kiezen. Freeloop start daarop een nieuwe sessie en vertelt haar wat er in de oude gebeurde; de oude blijft zoals ze was.

Als een sessie haar account- of beurtlimiet bereikt, of steeds mislukt, biedt een banner aan om verder te gaan op een ander profiel.

## Helpers

De agent van een sessie kan helpers starten: andere sessies die op de achtergrond in haar map voor haar werken, terwijl hij doorgaat. Hij kan ze meer sturen, op hun antwoorden wachten en ze stoppen. Een helper kan op een ander profiel draaien, zodat een agent een zoektocht aan een goedkoper model kan geven of een review aan een andere agent. Helpers staan in de zijbalk onder hun sessie en in het tabblad **Helpers** van het paneel, en de kosten van de sessie tellen die van hen mee.

- **Er een starten wordt gevraagd.** De kaart noemt welk profiel, model en welke modus de helper zou krijgen, en wat hem gezegd wordt. **Altijd toestaan** staat helpers op dat profiel toe voor de sessie; een regel voor `helper:<profile>` doet het overal, en een weigerregel voor `helper:*` weigert elke helper, ook in bypass.
- **Een helper is nooit losser dan zijn sessie.** Hij draait in de modus van de sessie of een strengere, met de eigen regels van de sessie, en wat hij doet wordt gevraagd zoals bij elke sessie.
- **Hooguit 4 werken tegelijk** voor een sessie, tenzij anders ingesteld in **Instellingen → Netwerk**. Een start daarboven, of op een profiel dat een bereikt budget tegenhoudt, wordt geweigerd, en de agent hoort waarom.
- **Antwoorden komen terug.** Het antwoord van een helper bereikt de agent als hij erop wacht, of, als de agent rust, in een eigen bericht, gemarkeerd als verstuurd door Freeloop.
- De ingebouwde agent heeft de helpertools zelf. Claude Code, Codex en andere externe agents krijgen ze van een MCP-server die Freeloop elk van hun sessies geeft; Gemini CLI, OpenCode en Copilot vragen misschien nog een keer naar de tool voor de kaart.

> Een helper heeft geen eigen helpers, en een sessie in een Docker-omgeving krijgt geen helpertools. Een profiel zet helpers uit met `helpers: false`.

## Subagents die een agent zelf start

Claude Code en Codex CLI kunnen zonder Freeloop subagents starten: als hun model dat zinvol vindt, of als erom wordt gevraagd, in welke woorden dan ook. Elke subagent krijgt hier een eigen sessie, met wat hem is gezegd, wat hij doet en wat hij antwoordt.

- **Waar ze staan.** Een subagent staat in de zijbalk onder zijn sessie zolang hij werkt of op een antwoord wacht. Daarna staat hij in het tabblad **Helpers** van het paneel, en ook zijn kaart in het gesprek leidt naar hem.
- **Wat hij vraagt, wordt hier beantwoord.** De kaart noemt de subagent. De regels en de modus zijn die van de sessie waarvoor hij werkt.
- **Zijn sessie werkt tot hij klaar is.** **Stoppen** beëindigt de beurt en elke subagent daarin. Om er maar één te stoppen: hem openen en **Deze subagent stoppen** kiezen.
- **Alleen zijn agent stuurt hem.** Een bericht, een modus of een model neemt hij niet aan. Daarvoor de agent een helper laten starten.
- **Wat hij kost.** Claude Code telt zijn subagents bij de sessie mee. Codex CLI zegt niet wat zijn subagents verbruiken; de kosten van de sessie noemen ze daarom als niet gemelde beurten.

> Copilot CLI, Gemini CLI en goose vertellen Freeloop niets over de subagents die ze starten; die staan er dus niet bij. OpenCode start er hier geen.

## Projectprofielen

Een vertrouwd project kan profielen toevoegen in zijn map `.freeloop/profiles/`. Die verschijnen in het formulier voor een nieuwe sessie in een eigen groep.

> Een project kan wat is toegestaan alleen verscherpen. De profielen ervan gebruiken de ingebouwde agent, starten in Vragen of Plannen, voegen alleen weigerregels toe en kunnen geen MCP-servers, geen token-optimalisator en geen reservemodel toevoegen.

Voor een vertrouwd project leest de ingebouwde agent eerst `AGENTS.md`, en `CLAUDE.md` als er geen `AGENTS.md` is. Freeloop schrijft er nooit in, en een profiel kan dit uitzetten.

## Agents uit het ACP-register

Agents die anderen in het ACP-register publiceren, zijn toe te voegen zonder zelf een preset te schrijven.

1. Onder **Instellingen → Profielen**, bij **Agents uit het ACP-register**, op **Het agentregister doorzoeken** klikken. De eerste keer **Het officiële ACP-register gebruiken** kiezen: er wordt pas verbinding met het register gemaakt als een adres is ingesteld, en het adres staat als `agents.registryURL` in `config.yaml`.
2. Elke agent laat zien hoe hij hier zou draaien: als npm-pakket met `npx`, als Python-pakket met `uvx`, of als programma dat bij de uitgever wordt opgehaald. Een agent die hier niet kan draaien, zegt waarom, bijvoorbeeld als de download geen SHA-256 heeft om mee te controleren. Een agent die in Freeloop zit, zegt dat.
3. **Toevoegen** laat precies zien wat er gaat draaien en bewaart dan een preset in `presets/harnesses/` met een vaste versie van de agent. Een programma wordt alleen bewaard als het past bij de SHA-256 uit het register. De agent krijgt een profiel met dezelfde naam.

Vermeldt het register een nieuwere versie, dan vervangt **Bijwerken naar …** hem; **Verwijderen** wist de preset en het opgehaalde programma.

> Deze agents zijn niet met Freeloop uitgeprobeerd, en elk is gemarkeerd als **Niet met Freeloop uitgeprobeerd**. Een externe agent draait zijn eigen gereedschap in zijn eigen proces, dus wat hij zonder te vragen doet, bereikt de toestemmingscontrole nooit. Eerst nalezen wat een agent is voordat hij wordt toegevoegd.

## Een eigen agent

Een eigen agent, in plaats van een bestaande, begint bij een sjabloon die het Agent Client Protocol al spreekt, het protocol dat Freeloop met elke externe agent gebruikt.

1. In **Instellingen → Profielen**, bij **Een eigen agent**, op **Nieuwe agent…** klikken.
2. Bij **Naam** een naam invullen en als **Sjabloon** **Python (alleen de standaardbibliotheek)** of **Go (met github.com/coder/acp-go-sdk)** kiezen.
3. Met **Map kiezen…** bepalen waar hij komt, daarna op **Maken en openen** klikken. Freeloop schrijft de agent daar in een nieuwe map die naar hem is genoemd, en opent `agent.py` of `main.go` in de editor. Ook bewaart het een agent-voorinstelling, het bestand dat zegt hoe de agent start, in de map `presets/harnesses/` van de gegevensmap van de app.
4. Een sessie starten en de agent kiezen onder **Profiel** in het formulier voor een nieuwe sessie; hij krijgt een profiel met dezelfde naam. Zoals hij geschreven is, antwoordt hij met "You said: …", en `read <path>` toont een aanroep van een hulpprogramma die Freeloop om een bestand vraagt.

Om hem uit te bouwen `respond` in `agent.py` of `main.go` vervangen door de eigen agent: die kan een model aanroepen, Freeloop vragen bestanden te lezen en te schrijven, opdrachten uit te voeren of om toestemming te vragen, en zijn antwoord stukje voor stukje sturen. De `README.md` in de map noemt die aanroepen, en de test ervan voert de agent uit zoals Freeloop dat doet: `python3 test_agent.py` of `go test ./...`. **Bewerken** naast de agent bij **Een eigen agent** opent het bestand weer. Het protocol zelf staat beschreven op [agentclientprotocol.com](https://agentclientprotocol.com).

Verandert er een bestand in de map van de agent, dan stopt elke sessie erop hem zodra zijn beurt voorbij is, en het volgende bericht start hem weer met de nieuwe code.

Zoals elke externe agent brengt hij eigen modeltoegang mee, en de sleutels van de aanbieders bereiken hem niet. Een sleutel die hij nodig heeft als geheim toevoegen aan een omgeving in Instellingen → Omgevingen en die omgeving voor de sessie kiezen: de agent krijgt het geheim als variabele. Een sleutel niet in de `env` van de voorinstelling schrijven: die is platte tekst en wordt niet uit transcripten verwijderd.

> Wat hij via Freeloop leest, schrijft en uitvoert, en elke toestemming waar hij om vraagt, gaat net als bij elke agent door de toestemmingscontrole; wat zijn eigen code zelf doet niet. **Nieuwe agent…** keurt de voorinstelling die het maakt meteen goed. Een voorinstelling die met de hand is geschreven of gewijzigd, wacht onder **Wacht op goedkeuring** in Instellingen → Toestemmingen voordat de agent start.

Om een agent weg te halen, zijn voorinstelling verwijderen. Zijn map blijft staan.
