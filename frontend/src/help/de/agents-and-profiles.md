# Agenten und Profile

Festlegen, welcher Agent eine Sitzung ausführt, sich bei ihm anmelden und die Einrichtung als Profil speichern.

## Eingebaute und externe Agenten

| Agent | Was er ist |
| --- | --- |
| Eingebaut | Der Agent von FreeLoop selbst. Er läuft auf einem hinzugefügten Anbieter und nutzt die Werkzeuge von FreeLoop: Dateien lesen und bearbeiten, Befehle ausführen und suchen. |
| Extern | Ein eigenständiges Programm, das FreeLoop startet, etwa Claude Code, Codex CLI, Copilot CLI, Gemini CLI, OpenCode, goose oder Cortex Code. Es bringt eigenen Modellzugang mit und nutzt daher die eingerichteten Anbieter nicht. |

FreeLoop gibt einem externen Agenten nie die Schlüssel der Anbieter oder eine Anmeldung beim Hersteller weiter. Kann ein Agent nicht starten, nennt das Formular für neue Sitzungen den Grund.

> Beim eingebauten Agenten entscheidet die Richtlinie über jede Dateiänderung und jeden Befehl. Ein externer Agent führt seine eigenen Werkzeuge in seinem eigenen Prozess aus, und nur das, wonach er fragt, erreicht FreeLoop; für alles andere gelten die Verbotsregeln nicht. Für einen nicht vertrauenswürdigen Agenten eignet sich eine Docker-Umgebung.

## Bei einem externen Agenten anmelden

Ein Agent mit Abonnement wie Claude Code meldet sich über sein eigenes Programm an, in einem Terminal. FreeLoop startet das unveränderte Programm und liest, speichert oder überträgt diese Anmeldung nie.

Die meisten dieser Agenten laufen mit Node.js. Fehlt es im Login-PATH oder ist es für einen Agenten zu alt, bietet seine Karte **Node.js installieren** an: FreeLoop lädt den offiziellen Build von nodejs.org herunter, behält ihn nur, wenn es der Build ist, den FreeLoop kennt, und lässt diese Agenten damit laufen. Sonst nutzt ihn nichts auf dem Computer, und Einstellungen → Anbieter entfernt ihn wieder. Meldet ein Agent, dass er nicht angemeldet ist, zeigt die Sitzung **Anmelden**, das die eigene Anmeldung des Agenten in einem Terminal-Tab ausführt. In einer Docker-Umgebung meldet sich der Agent im Container der Sitzung an, einmal je Sitzung.

**Einstellungen → Anbieter** und das Formular für neue Sitzungen zeigen, was jeder Agent braucht:

| Agent | Was er braucht |
| --- | --- |
| Claude Code | Einmal auf **Anmelden** klicken, im Tab **Terminal** der Sitzung oder in der Sitzung, wenn er danach fragt. In einem nicht vertrauenswürdigen Projekt richtet er sich nach den eigenen Einstellungen in `~/.claude` und lässt die des Projekts außer Acht: seine `CLAUDE.md`, `.mcp.json`, Hooks und Skills. |
| Codex CLI | Einmal auf **Anmelden** klicken, im Tab **Terminal** der Sitzung oder in der Sitzung, wenn er danach fragt, oder `CODEX_API_KEY` oder `OPENAI_API_KEY` als Geheimnis der Umgebung der Sitzung hinzufügen. In einem nicht vertrauenswürdigen Projekt startet er nicht, solange das Projekt Einstellungen für ihn hat (`config.toml`, `rules` oder `agents` in `.codex`), da er ohne Rückfrage danach handeln würde. |
| Copilot CLI | Ein Copilot-Abo, ein eigenes oder eines von einer Organisation. Einmal auf **Anmelden** klicken, im Tab **Terminal** der Sitzung oder in der Sitzung, wenn er danach fragt. Jede Nachricht verbraucht Premium-Anfragen des Abos, und die Copilot-Richtlinie der Organisation muss Copilot CLI erlauben. In einem nicht vertrauenswürdigen Projekt startet es nicht, solange das Projekt oder das Git-Repository, in dem es liegt, Hooks dafür hat (`.github/hooks` oder Hooks in `.github/copilot/settings.json` oder `.claude/settings.json`), da es sie ohne Rückfrage ausführen würde. |
| OpenCode | Im Tab **Terminal** der Sitzung auf **Anmelden** klicken, um einen Anbieter hinzuzufügen, oder seinen API-Key als Geheimnis der Umgebung hinzufügen. Ohne beides nutzt es die gehosteten kostenlosen Modelle von OpenCode, sodass Prompts und Code dorthin gehen. Es startet hier keine Subagenten, da deren Rückfragen niemanden erreichen würden. In einem nicht vertrauenswürdigen Projekt startet es nicht, solange das Projekt oder das Git-Repository, in dem es liegt, Einstellungen dafür hat (`opencode.json` oder Plugins, Werkzeuge, Agenten, Modi oder Befehle in `.opencode`), da es ohne Rückfrage danach handeln würde. |
| goose | Installieren, dann `goose configure` ausführen. Mit `gemini-cli`, `cursor-agent`, `pi-acp` oder `codex` als Anbieter startet es nicht, da goose diese Agenten ausführt, ohne dass jemand gefragt wird. In einem nicht vertrauenswürdigen Projekt startet es nicht, solange das Projekt Plugins dafür hat (in `.agents/plugins`), da es deren Hooks und Programme ohne Rückfrage ausführen würde. |
| Gemini CLI | Einen API-Key als `GEMINI_API_KEY` in den Geheimnissen der Umgebung hinzufügen. Keine Google-Anmeldung damit verwenden. |
| Cortex Code | Der Agent von Snowflake. Mit dem Installer von Snowflake installieren, dann einmal `cortex` ausführen und eine Snowflake-Verbindung wählen, angemeldet im Browser oder mit einem Programmatic Access Token. Er rechnet AI Credits über dieses Snowflake-Konto ab und führt dort SQL mit der Rolle der Verbindung aus. In einem nicht vertrauenswürdigen Projekt startet er nicht, solange das Projekt Hooks für ihn hat (in den Einstellungen unter `.cortex/` oder `.claude/`), da er sie ohne Rückfrage ausführen würde. |

Danach den Agenten in der Einrichtungshilfe mit seiner Schaltfläche wählen, etwa **Claude Code nutzen**; das macht ihn auch zum Standard für neue Sitzungen. Oder beim Start einer Sitzung sein Profil wählen.

## Ein Profil anlegen

Ein Profil ist eine gespeicherte Festlegung, wie eine Sitzung läuft, abgelegt als YAML-Datei im Ordner `profiles/` im Datenordner der App. Das eingebaute Profil Default ist der eingebaute Agent mit allen Werkzeugen.

![Die Seite Profile](profiles)

Unter **Einstellungen → Profile** auf **Neues Profil** klicken oder bei einem bestehenden auf **Bearbeiten**. Festlegen lassen sich:

- Agent: der eingebaute oder ein externer.
- Anbieter, Modell und ein Ausweichmodell, für den eingebauten Agenten.
- Berechtigungsmodus, Aufwand, Token-Optimierer und Höchstzahl an Modellaufrufen pro Nachricht.
- System-Prompt, der den eigenen des eingebauten Agenten ergänzt.
- Angebotene Werkzeuge, Fähigkeiten und MCP-Server.
- Ob die `AGENTS.md` oder `CLAUDE.md` des Projekts gelesen wird.
- Slash-Befehle: ein Name und ein vorbereiteter Prompt. Sie funktionieren mit jedem Agenten, neben dessen eigenen; bei gleichem Namen gilt der Befehl des Profils.

Regeln und Hooks stehen im YAML. Zum Bearbeiten **YAML** wählen.

> Ein Hook kann einen Werkzeugaufruf stoppen. Freigeben kann er keinen.

## Profile wählen und wechseln

- Neue Sitzungen nutzen das Standardprofil, sofern im Formular für neue Sitzungen kein anderes gewählt wird.
- Der Standard lässt sich unter **Einstellungen → Sitzungen** bei Profil ändern.
- Um den eingebauten Standard zu ersetzen, bei Default auf Bearbeiten klicken und speichern. **Zurücksetzen** stellt den eingebauten wieder her.

Eine Sitzung behält ihren Agenten. Um mit einem anderen weiterzumachen, **Weitere Aktionen** öffnen und unter **Fortfahren mit** ein Profil wählen. FreeLoop startet darauf eine neue Sitzung und teilt ihr mit, was in der alten geschah; die alte bleibt unverändert.

Erreicht eine Sitzung ihr Konto- oder Rundenlimit oder scheitert sie wiederholt, bietet ein Banner an, mit einem anderen Profil fortzufahren.

## Helfer

Der Agent einer Sitzung kann Helfer starten: andere Sitzungen, die im Hintergrund in ihrem Ordner für sie arbeiten, während er weitermacht. Er kann ihnen mehr schicken, auf ihre Antworten warten und sie anhalten. Ein Helfer kann auf einem anderen Profil laufen, so gibt ein Agent eine Suche an ein günstigeres Modell oder eine Prüfung an einen anderen Agenten. Helfer stehen in der Seitenleiste unter ihrer Sitzung und im Reiter **Helfer** des Panels, und die Kosten der Sitzung schließen ihre ein.

- **Einen zu starten wird erfragt.** Die Karte nennt Profil, Modell und Modus, die der Helfer bekäme, und was ihm gesagt wird. **Immer erlauben** erlaubt Helfer auf diesem Profil für die Sitzung; eine Regel für `helper:<profile>` tut es überall, und eine Ablehnungsregel für `helper:*` lehnt jeden Helfer ab, auch im Bypass.
- **Ein Helfer ist nie lockerer als seine Sitzung.** Er läuft im Modus der Sitzung oder einem strengeren, mit den eigenen Regeln der Sitzung, und was er tut, wird wie bei jeder Sitzung erfragt.
- **Höchstens 4 arbeiten gleichzeitig** für eine Sitzung, sofern unter **Einstellungen → Netzwerk** nicht anders gesetzt. Ein Start darüber, oder auf einem Profil, das ein erreichtes Budget hält, wird abgelehnt, und der Agent erfährt warum.
- **Antworten kommen zurück.** Die Antwort eines Helfers erreicht den Agenten, wenn er auf sie wartet, oder, wenn der Agent ruht, in einer eigenen Nachricht, als von FreeLoop gesendet gekennzeichnet.
- Der eingebaute Agent hat die Helfer-Werkzeuge selbst. Claude Code, Codex und andere externe Agenten bekommen sie von einem MCP-Server, den FreeLoop jeder ihrer Sitzungen gibt; Gemini CLI, OpenCode und Copilot fragen vor der Karte womöglich noch einmal nach dem Werkzeug.

> Ein Helfer hat keine eigenen Helfer, und eine Sitzung in einer Docker-Umgebung bekommt keine Helfer-Werkzeuge. Ein Profil schaltet Helfer mit `helpers: false` aus.

## Subagenten, die ein Agent selbst startet

Claude Code und Codex CLI können ohne FreeLoop Subagenten starten: wenn ihr Modell es für sinnvoll hält oder wenn darum gebeten wird, egal mit welchen Worten. Jeder bekommt hier eine eigene Sitzung mit dem, was ihm gesagt wurde, was er tut und was er antwortet.

- **Wo sie stehen.** Ein Subagent steht in der Seitenleiste unter seiner Sitzung, solange er arbeitet oder auf eine Antwort wartet. Danach steht er im Reiter **Helfer** des Panels, und auch seine Karte im Gespräch führt zu ihm.
- **Was er fragt, wird hier beantwortet.** Die Karte nennt den Subagenten. Es gelten die Regeln und der Modus der Sitzung, für die er arbeitet.
- **Seine Sitzung arbeitet, bis er fertig ist.** **Stoppen** beendet die Runde und jeden Subagenten darin. Um nur einen zu stoppen, ihn öffnen und **Diesen Subagenten stoppen** wählen.
- **Nur sein Agent steuert ihn.** Eine Nachricht, einen Modus oder ein Modell nimmt er nicht an. Dafür den Agenten einen Helfer starten lassen.
- **Was er kostet.** Claude Code zählt seine Subagenten bei der Sitzung mit. Codex CLI sagt nicht, was seine Subagenten verbrauchen; die Kosten der Sitzung nennen sie deshalb als nicht gemeldete Runden.

> Copilot CLI, Gemini CLI und goose sagen FreeLoop nichts von den Subagenten, die sie starten; diese sind daher nicht aufgeführt. OpenCode startet hier keine.

## Projektprofile

Ein vertrauenswürdiges Projekt kann in seinem Ordner `.freeloop/profiles/` Profile hinzufügen. Diese erscheinen im Formular für neue Sitzungen in einer eigenen Gruppe.

> Ein Projekt kann das Erlaubte nur verschärfen. Seine Profile nutzen den eingebauten Agenten, starten in Fragen oder Planen, fügen nur Verbotsregeln hinzu und können keine MCP-Server, keinen Token-Optimierer und kein Ausweichmodell hinzufügen.

In einem vertrauenswürdigen Projekt liest der eingebaute Agent zuerst `AGENTS.md` und, falls es keine `AGENTS.md` gibt, `CLAUDE.md`. FreeLoop schreibt nie in diese Dateien, und ein Profil kann das Lesen abschalten.

## Agenten aus der ACP-Registry

Agenten, die andere in der ACP-Registry veröffentlichen, lassen sich ohne eigenes Preset hinzufügen.

1. In **Einstellungen → Profile** unter **Agenten aus der ACP-Registry** auf **Die Agenten-Registry durchsuchen** klicken. Beim ersten Mal **Die offizielle ACP-Registry verwenden** wählen: Mit der Registry verbindet sich nichts, bevor eine Adresse eingetragen ist, und die Adresse steht als `agents.registryURL` in `config.yaml`.
2. Jeder Agent zeigt, wie er hier liefe: als npm-Paket mit `npx`, als Python-Paket mit `uvx` oder als Programm, das von seinem Herausgeber geladen wird. Einer, der hier nicht laufen kann, sagt warum, etwa wenn sein Download keine SHA-256 zum Prüfen hat. Einer, der in FreeLoop enthalten ist, sagt das.
3. **Hinzufügen** zeigt genau, was laufen wird, und speichert dann ein Preset in `presets/harnesses/` mit fester Version des Agenten. Ein Programm wird nur behalten, wenn es zur SHA-256 aus der Registry passt. Der Agent kommt mit einem gleichnamigen Profil.

Führt die Registry eine neuere Version, ersetzt **Auf … aktualisieren** sie; **Entfernen** löscht das Preset und das geladene Programm.

> Diese Agenten wurden nicht mit FreeLoop erprobt, und jeder ist als **Nicht mit FreeLoop erprobt** markiert. Ein externer Agent führt seine Werkzeuge in seinem eigenen Prozess aus, also erreicht, was er ohne zu fragen tut, die Berechtigungsprüfung nie. Vor dem Hinzufügen nachlesen, was ein Agent ist.

## Ein eigener Agent

Ein eigener Agent, statt eines vorhandenen, entsteht aus einer Vorlage, die bereits das Agent Client Protocol spricht, das Protokoll, das FreeLoop mit jedem externen Agenten nutzt.

1. Unter **Einstellungen → Profile** bei **Ein eigener Agent** auf **Neuer Agent…** klicken.
2. Unter **Name** einen Namen eingeben und als **Vorlage** **Python (nur Standardbibliothek)** oder **Go (mit github.com/coder/acp-go-sdk)** wählen.
3. Mit **Ordner wählen…** festlegen, wohin er kommt, dann auf **Erstellen und öffnen** klicken. FreeLoop schreibt den Agenten dort in einen neuen, nach ihm benannten Ordner und öffnet `agent.py` oder `main.go` im Editor. Außerdem legt es im Ordner `presets/harnesses/` im Datenordner der App eine Startdatei an, die sagt, wie der Agent gestartet wird.
4. Eine Sitzung starten und den Agenten im Formular für neue Sitzungen unter **Profil** wählen; er bringt ein Profil mit seinem Namen mit. So wie geschrieben antwortet er mit „You said: …“, und `read <path>` zeigt einen Werkzeugaufruf, der FreeLoop um eine Datei bittet.

Zum Ausbauen `respond` in `agent.py` oder `main.go` durch den eigenen Agenten ersetzen: Er kann ein Modell aufrufen, FreeLoop bitten, Dateien zu lesen und zu schreiben, Befehle auszuführen oder um Erlaubnis zu fragen, und seine Antwort Stück für Stück senden. Die `README.md` im Ordner nennt diese Aufrufe, und sein Test führt den Agenten so aus, wie FreeLoop es tut: `python3 test_agent.py` oder `go test ./...`. **Bearbeiten** neben dem Agenten unter **Ein eigener Agent** öffnet die Datei wieder. Das Protokoll selbst ist unter [agentclientprotocol.com](https://agentclientprotocol.com) beschrieben.

Ändert sich eine Datei im Ordner des Agenten, stoppt ihn jede Sitzung darauf, sobald seine Runde vorbei ist, und die nächste Nachricht startet ihn mit dem neuen Code wieder.

Wie jeder externe Agent bringt er eigenen Modellzugang mit, und die Schlüssel der Anbieter erreichen ihn nicht. Einen Schlüssel, den er braucht, als Geheimnis einer Umgebung unter Einstellungen → Umgebungen hinzufügen und diese Umgebung für die Sitzung wählen: Der Agent bekommt das Geheimnis als Variable. Einen Schlüssel nicht unter `env` in die Startdatei schreiben; sie ist Klartext und wird nicht aus Transkripten entfernt.

> Was er über FreeLoop liest, schreibt und ausführt, und jede Erlaubnis, um die er fragt, geht wie bei jedem Agenten durch die Berechtigungsprüfung; was sein eigener Code selbst tut, nicht. **Neuer Agent…** gibt die Startdatei, die es anlegt, gleich frei. Eine von Hand geschriebene oder geänderte Startdatei wartet unter **Wartet auf Freigabe** in Einstellungen → Berechtigungen, bevor der Agent startet.

Um einen Agenten zu entfernen, seine Startdatei löschen. Sein Ordner bleibt.
