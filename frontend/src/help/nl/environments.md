# Omgevingen

Kiezen waar de opdrachten van een sessie draaien en wat elke keuze tegenhoudt.

Een omgeving is waarmee de opdrachten van een sessie draaien: variabelen, geheimen, de hulpprogramma's die de agent mag gebruiken en de modus waarin nieuwe sessies starten. Omgevingen worden beheerd in Instellingen → Omgevingen met **Omgeving toevoegen**, **Bewerken** en **Verwijderen** (**Herstellen** voor een ingebouwde). Ingebouwd zijn „Local” en „Sandbox”.

## Een omgeving kiezen

- Voor één sessie het menu **Omgeving** in het formulier voor een nieuwe sessie gebruiken. Daar staat wat de agent er inperkt, en het biedt de sandbox aan waar niets dat doet.
- Als standaard begint het formulier met de standaardomgeving van het project, of, voor projecten zonder eigen omgeving, met de omgeving die in Instellingen → Sessies is gekozen.
- **Startmodus van nieuwe sessies** bepaalt de modus waarin sessies beginnen. Een profiel met een eigen modus gaat voor.

Een vertrouwd project kan in `.freeloop/settings.yaml` een van de ingestelde omgevingen voorstellen, met een regel zoals `environment: sandboxed`. Het formulier begint dan met die omgeving, gemarkeerd als voorstel van het project, tenzij er zelf een standaardomgeving is gekozen. Het blijft een voorstel: een sessie die op een andere manier start, zoals uit de wachtrij, een planning of een AFK-run, houdt de ingestelde standaarden. Een omgeving die niet bestaat, op goedkeuring wacht of hier niet kan draaien, staat in plaats daarvan bij de problemen van het project.

Een sessie toont naast de titel en in de zijbalk wat haar inperkt: **Sandbox**, **Docker** of **SSH**. Een klik erop toont wat de sessie kan bereiken. **Agent niet in de sandbox** betekent dat de omgeving een sandbox heeft en dat de agent van deze sessie daarbuiten draait: ze begon voordat FreeLoop hem erin kon zetten, of in een AFK-run die dat niet kon. Een sessie zonder teken draait op deze computer met alle rechten van het gebruikersaccount.

![De pagina Omgevingen](environments)

Voor een repository dat niet te vertrouwen is, of een agent die zonder vraag bij elke opdracht moet werken, past „Sandbox”.

## Local

Opdrachten draaien op deze computer, in de projectmap, met alle rechten van het gebruikersaccount.

> Niets beperkt ze. De toestemmingscontrole vraagt nog steeds voordat een opdracht draait, maar een goedgekeurde opdracht kan alles lezen en wijzigen wat het eigen account kan. Local is geen sandbox.

Standaard kunnen de opdrachten, agents en terminals van een lokale omgeving de eigen SSH-agent gebruiken, zodat `git push` en `git pull` via SSH werken. Dat betekent ook dat een goedgekeurde opdracht de eigen SSH-sleutels voor iets anders kan gebruiken, zoals inloggen op een server.

Om dat te voorkomen, in de omgeving **Opdrachten en agents mogen de eigen SSH-agent gebruiken** uitzetten. Git via SSH heeft dan een andere toegang nodig, zoals HTTPS.

## Sandbox

In de sandbox kan een opdracht alleen in het project schrijven en daarbuiten weinig lezen. Daarom draaien opdrachten zonder te vragen, en gaan weigerregels nog steeds voor: alleen bij een opdracht die voor hen kan verbergen wat ze uitvoert, wordt gevraagd. Als de sandbox niet kan worden toegepast, draait er niets. Waaruit ze bestaat, hangt van de agent af:

- **De ingebouwde agent** laat FreeLoop zijn opdrachten uitvoeren. Ze draaien {{onder de macOS-sandbox|ook in een container, want Windows heeft geen sandbox die FreeLoop kan gebruiken|onder bubblewrap (zie Problemen oplossen als het niet start)}}.
- **Elke andere agent**, zoals Claude Code of Codex CLI, voert zijn opdrachten zelf uit. FreeLoop maakt voor de sessie een Docker-container en start de agent daarin.

Geïnstalleerde pakketten die pnpm, Bun of uv heeft gekoppeld vanuit een opslag die alle projecten delen, zijn in de sandbox alleen-lezen, want een wijziging eraan zou elk project raken. Het gesprek zegt welke het zijn en hoe ze als kopieën te installeren zijn.

### Agents in een container

De agent, zijn opdrachten, zijn MCP-servers en de terminal van de sessie draaien in de container. Die:

- ziet de mappen van de sessie en verder niets van deze computer: geen andere bestanden, SSH-sleutels, aanmeldingen of instellingen van agents
- kan daar geen bestanden wijzigen waar andere hulpprogramma's naar handelen, zoals `.git/config`, git-hooks, `CLAUDE.md` of `.vscode`. Wijzigt een programma er toch een, dan stopt FreeLoop de sandbox en zet het bestand terug
- bereikt alleen de hosts die de agent nodig heeft en die in de omgeving staan. Wordt een programma van een andere weggehouden, dan zegt het gesprek dat, met een knop om die **toe te staan**

**Docker.** Docker Desktop, OrbStack, Colima of een andere Docker moet geïnstalleerd zijn; FreeLoop start het. De eerste sessie van een agent maakt de image van de container, wat een paar minuten duurt. Daarna start een sessie in seconden.

**Aanmelden.** In de eerste sessie op **Aanmelden** klikken. Vanaf dan is de agent voor al zijn sandboxes aangemeld. De aanmelding staat in een Docker-volume dat alleen de agent leest; **Afmelden** in Instellingen → Omgevingen verwijdert haar. Een API-sleutel bij de geheimen van de omgeving werkt ook, en Gemini CLI heeft er een nodig.

**Hulpprogramma's.** Elke container heeft git, Node.js en Python. Een project in Go, Rust, Java, .NET, Ruby, PHP, Elixir of Swift krijgt de officiële image daarvoor. Voor iets anders bij **Image van de container** een image noemen die op Debian of Ubuntu is gebouwd. goose en Cortex Code hebben er een nodig waarin ze zijn geïnstalleerd.

**Pakketten.** npm, pip en de andere registers zijn pas te bereiken als ze zijn toegestaan, in het gesprek of bij **Netwerk** in de omgeving.

Een paar dingen werken er anders:

- De container is Linux. Pakketten die erin worden geïnstalleerd, zoals `node_modules`, zijn voor Linux en draaien op deze computer misschien niet. In een eigen worktree houdt een sessie ze apart.
- Een server die erin wordt gestart, opent niet in de browser, en `git push` via SSH werkt niet.
- Een map met een eigen Git-repository erin, zoals een submodule, is daar niet te hernoemen of te verwijderen, en een map met een bestand dat onder een weigerregel valt ook niet. Dat zelf doen.
- Een AFK-run heeft een agent in de sandbox zodra die daar in het project heeft gewerkt. Blijft er een buiten, dan zegt het venster van de run dat.

### De opdrachten van de ingebouwde agent

{{Onder de macOS-sandbox|In de container|Onder bubblewrap}} geldt voor opdrachten:

- schrijven alleen in het project, de caches ervan en tijdelijke bestanden
- geen lezen van de thuismap (behalve gangbare toolchains), opstartbestanden van de shell of de eigen configuratie van git
- geen schrijven in `.git/config`, git-hooks, geneste `.git`- of `.freeloop`-mappen of andere bestanden waar hulpprogramma's later naar handelen
- geen hernoemen of verwijderen van een map met een Git-repository erin
- standaard alleen {{het netwerk van deze computer zelf|de hosts die in de omgeving staan|het netwerk van deze computer zelf}} bereikbaar

{{Voor het verlaten van de sandbox wordt elke keer gevraagd.|Niets komt de container uit.|Voor het verlaten van de sandbox wordt elke keer gevraagd.}} MCP-servers draaien daarbuiten.

FreeLoop kijkt na wat opdrachten in het project hebben achtergelaten. Een nieuwe Git-repository die git een programma zou laten uitvoeren, wordt eruit gehaald, en het gesprek zegt waar die staat. Het noemt ook andere nieuwe bestanden waar hulpprogramma's naar handelen. Die bekijken voordat het project elders wordt geopend.

### Netwerk en mappen

**Netwerk** kan op **Alleen deze computer**, **Deze computer en de hosts die hier staan** of **Geen** worden gezet. Met een lijst van hosts moet een hulpprogramma de proxy gebruiken die de sandbox opzet. Een container bereikt deze computer nooit, wat er ook is ingesteld. Daarnaast kunnen meer mappen worden toegevoegd die gelezen of beschreven mogen worden.

> Geen sandbox is volmaakt. Een opdracht kan nog steeds een bestand schrijven dat later met de hand wordt uitgevoerd, zoals een `Makefile`, dus de diff lezen. Een agent die op een dwaalspoor wordt gebracht, kan naar de hosts die hij bereikt sturen wat hij heeft gelezen en daar zijn aanmelding gebruiken; dus weinig toestaan. Sommige hosts leiden verder dan FreeLoop kan zien: de servers van Google, PyPI en crates.io antwoorden ook voor andere websites. {{Buiten een container bereikt Alleen deze computer nog steeds al het andere dat op deze computer luistert.|Een container is een Linux dat alle containers van deze computer delen.|Een container deelt de kernel van deze computer, en daarbuiten bereikt Alleen deze computer nog steeds al het andere dat op deze computer luistert.}}

## Docker

Voor een devcontainer of een eigen inrichting. Elke sessie krijgt een eigen container, waarin de projectmap op hetzelfde pad wordt gedeeld. Anders dan „Sandbox” bereikt die het hele internet, en vragen de opdrachten erin. Opdrachten en externe agents draaien daarin, dus ze zien het project en de image, niet de rest van de eigen bestanden. Een map met iets erin dat FreeLoop nooit leest, zoals de thuismap met de SSH-sleutels, is in Docker niet te gebruiken.

- Een image opgeven, of de `.devcontainer/devcontainer.json` van het project gebruiken; daarvoor moet het project vertrouwd zijn.
- Een **Inrichtingsopdracht** draait één keer nadat de container is gemaakt, en een **Statuscontrole** draait voor elke start van een sessie.
- Nodig is Docker Desktop, of Colima met de docker-CLI.
- Git werkt erin, alleen kan een agent er geen nieuwe worktrees maken. Voor „Sandbox” geldt dat ook.
- Een kleine container ernaast bewaakt de bestanden die daarin alleen-lezen zijn. De image ervan, waar ook de sandbox op bouwt, wordt één keer gedownload, ongeveer 450 MB.

De meeste externe agents hebben Node.js in de image nodig, zoals `node:22-bookworm` dat heeft. In de container van elke sessie begint een agent opnieuw:

- Hij wordt daar één keer gedownload, wat enkele minuten kan duren.
- Hij is niet aangemeld. In het tabblad **Terminal** van de sessie op **Aanmelden** klikken, één keer per sessie. De aanmelding blijft in de container en wordt samen daarmee verwijderd. Neemt de agent een API-sleutel, dan maakt er een bij de geheimen van de omgeving dat overbodig.
- Codex CLI meldt zich aan met een code. Zet daarvoor eerst in de beveiligingsinstellingen van ChatGPT het aanmelden met een apparaatcode aan, of vraag dat aan de beheerder van de workspace.

> Een container is geen kluis. Hij heeft netwerktoegang, draait als de gebruiker van de image (vaak root) en kan alles in de gedeelde projectmap wijzigen. Alleen-lezen zijn de `.freeloop`-map van het project, de devcontainer-bestanden, en `.git/config` en de git-hooks van de repository. Wijzigt een programma er toch een, dan stopt FreeLoop de container en meldt dat. Het bestand wordt teruggezet, en wat in een map is bijgekomen wordt eruit gehaald. De rest van `.git` blijft beschrijfbaar, net als hooks die een project bij zijn bestanden heeft, zoals in `.husky`, dus met zo'n checkout in de eigen terminal voorzichtig zijn.

## SSH

Opdrachten draaien op een andere machine, in een werkkopie die gelijk wordt gehouden met het project op deze computer. Bij **Host** een naam uit `~/.ssh/config` of `user@host` invullen.

Eerst één keer in een terminal `ssh` naar die host uitvoeren en de vingerafdruk controleren, want FreeLoop accepteert uit zichzelf geen hostsleutel. Inloggen gaat met de eigen sleutels en ssh-agent; FreeLoop leest ze nooit.

De andere machine wordt niet vertrouwd:

- Geheimen, bestanden die onder een weigerregel vallen, wat het project negeert en de bestanden van git-submodules worden er niet naartoe gekopieerd.
- Alleen gewone bestanden komen terug. Instellingen waarnaar deze computer of een agent zou handelen, zoals `.git`, `.claude` en `AGENTS.md`, komen niet terug.
- Andere wijzigingen komen wel terug, dus de diff lezen voordat er iets wordt uitgevoerd.
- De code, en de variabelen en geheimen van deze omgeving, gaan naar die machine.

Als de verbinding wegvalt of een opdracht meer wijzigt dan in één keer terugkomt, gaat de volgende opdracht ermee verder. Start de sessie opnieuw voordat alles hier is, dan blijft de oude werkkopie op die machine staan, en een melding zegt waar.

Alleen een machine gebruiken die gemist kan worden. Voorlopig werkt een SSH-omgeving alleen met de ingebouwde agent.

## Variabelen en geheimen

- **Variabelen** zijn één `KEY=value` per regel en worden toegevoegd aan de omgeving van elke opdracht.
- **Geheimen** worden toegevoegd met **Geheim toevoegen**. Ze worden bewaard in {{de macOS-sleutelhanger|Windows Referentiebeheer|de sleutelbos van het systeem}}, bij de start van een opdracht als variabelen meegegeven en uit transcripten verwijderd.

Het verwijderen dekt waarden die FreeLoop kent. Tekst die een model al heeft ontvangen, verandert niet, dus een geheim dat een opdracht afdrukt, kan het model bereiken.

Een omgeving die met de hand in haar YAML-bestand is bewerkt, wacht op goedkeuring in Instellingen → Toestemmingen voordat een sessie haar kan gebruiken.
