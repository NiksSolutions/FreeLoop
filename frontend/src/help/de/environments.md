# Umgebungen

Festlegen, wo die Befehle einer Sitzung laufen und was jede Wahl zurückhält.

Eine Umgebung ist das, womit die Befehle einer Sitzung laufen: Variablen, Geheimnisse, die Werkzeuge, die der Agent nutzen darf, und der Modus, in dem neue Sitzungen starten. Verwaltet werden Umgebungen unter Einstellungen → Umgebungen mit **Umgebung hinzufügen**, **Bearbeiten** und **Löschen** (**Zurücksetzen** bei einer eingebauten). Eingebaut sind „Local“ und „Sandbox“.

## Eine Umgebung wählen

- Für eine einzelne Sitzung das Menü **Umgebung** im Formular für neue Sitzungen nutzen. Es sagt, was den Agenten dort einschränkt, und bietet die Sandbox an, wo nichts es tut.
- Als Vorgabe beginnt das Formular mit der Standardumgebung des Projekts oder, bei Projekten ohne eigene, mit der unter Einstellungen → Sitzungen gewählten.
- **Startmodus neuer Sitzungen** legt den Modus fest, in dem Sitzungen beginnen. Ein Profil mit eigenem Modus hat Vorrang.

Ein vertrautes Projekt kann in `.freeloop/settings.yaml` eine der eingerichteten Umgebungen vorschlagen, mit einer Zeile wie `environment: sandboxed`. Das Formular beginnt dann mit ihr, als Vorschlag des Projekts gekennzeichnet, außer eine selbst gewählte Standardumgebung gilt. Es bleibt ein Vorschlag: Eine Sitzung, die anders startet, etwa aus der Warteschlange, einem Zeitplan oder einem AFK-Lauf, behält die eingestellten Vorgaben. Eine Umgebung, die es nicht gibt, die auf Freigabe wartet oder die hier nicht laufen kann, erscheint stattdessen unter den Problemen des Projekts.

Eine Sitzung zeigt neben ihrem Titel und in der Seitenleiste, was sie einschränkt: **Sandbox**, **Docker** oder **SSH**. Ein Klick darauf zeigt, was die Sitzung erreicht. **Agent nicht in der Sandbox** heißt, dass die Umgebung eine Sandbox hat und der Agent dieser Sitzung außerhalb läuft: Sie begann, bevor FreeLoop ihn hineinbringen konnte, oder in einem AFK-Lauf, der es nicht konnte. Eine Sitzung ohne Zeichen läuft auf diesem Computer mit allen Rechten des Benutzerkontos.

![Die Seite Umgebungen](environments)

Für ein Repository, dem nicht zu trauen ist, oder einen Agenten, der ohne Rückfrage bei jedem Befehl arbeiten soll, passt „Sandbox“.

## Local

Befehle laufen auf diesem Computer, im Projektordner, mit allen Rechten des Benutzerkontos.

> Nichts schränkt sie ein. Die Berechtigungsprüfung fragt weiterhin, bevor ein Befehl läuft, aber ein freigegebener Befehl kann alles lesen und ändern, was das eigene Konto kann. Local ist keine Sandbox.

Standardmäßig können Befehle, Agenten und Terminals einer lokalen Umgebung den eigenen SSH-Agenten nutzen, sodass `git push` und `git pull` über SSH funktionieren. Das heißt aber auch: Ein freigegebener Befehl kann die eigenen SSH-Schlüssel für alles andere nutzen, etwa zum Anmelden an einem Server.

Um das zu verhindern, in der Umgebung **Befehle und Agenten dürfen den eigenen SSH-Agenten nutzen** abwählen. Git über SSH braucht dann einen anderen Zugang, etwa HTTPS.

## Sandbox

In der Sandbox kann ein Befehl nur im Projekt schreiben und außerhalb wenig lesen. Deshalb laufen Befehle ohne Rückfrage, und Verbotsregeln haben weiterhin Vorrang: Nur bei einem Befehl, der vor ihnen verbergen kann, was er ausführt, wird gefragt. Lässt sich die Sandbox nicht anwenden, läuft nichts. Woraus sie besteht, hängt vom Agenten ab:

- **Der eingebaute Agent** lässt FreeLoop seine Befehle ausführen. Sie laufen {{unter der macOS-Sandbox|ebenfalls in einem Container, denn Windows hat keine Sandbox, die FreeLoop nutzen kann|unter bubblewrap (siehe Fehlerbehebung, falls es nicht startet)}}.
- **Jeder andere Agent**, etwa Claude Code oder Codex CLI, führt seine Befehle selbst aus. FreeLoop macht für die Sitzung einen Docker-Container und startet den Agenten darin.

Installierte Pakete, die pnpm, Bun oder uv aus einem Speicher verlinkt hat, den sich alle Projekte teilen, sind in der Sandbox schreibgeschützt, denn eine Änderung daran träfe jedes Projekt. Die Unterhaltung sagt, welche es sind und wie sie sich als Kopien installieren lassen.

### Agenten im Container

Der Agent, seine Befehle, seine MCP-Server und das Terminal der Sitzung laufen im Container. Er:

- sieht die Ordner der Sitzung und sonst nichts von diesem Computer: keine anderen Dateien, SSH-Schlüssel, Anmeldungen oder Einstellungen von Agenten
- kann dort keine Dateien ändern, nach denen andere Werkzeuge handeln, etwa `.git/config`, Git-Hooks, `CLAUDE.md` oder `.vscode`. Ändert ein Programm trotzdem eine, hält FreeLoop die Sandbox an und stellt die Datei wieder her
- erreicht nur die Hosts, die der Agent braucht, und die in der Umgebung aufgeführten. Wird ein Programm von einem anderen ferngehalten, sagt es die Unterhaltung, mit einer Schaltfläche, um ihn zu **erlauben**

**Docker.** Docker Desktop, OrbStack, Colima oder ein anderes Docker muss installiert sein; FreeLoop startet es. Die erste Sitzung eines Agenten baut das Image des Containers, das dauert einige Minuten. Danach startet eine Sitzung in Sekunden.

**Anmelden.** In der ersten Sitzung auf **Anmelden** klicken. Von da an ist der Agent für alle seine Sandboxes angemeldet. Die Anmeldung liegt in einem Docker-Volume, das nur der Agent liest; **Abmelden** unter Einstellungen → Umgebungen entfernt sie. Ein API-Schlüssel unter den Geheimnissen der Umgebung geht auch, und Gemini CLI braucht einen.

**Werkzeuge.** Jeder Container hat git, Node.js und Python. Ein Projekt in Go, Rust, Java, .NET, Ruby, PHP, Elixir oder Swift bekommt das offizielle Image dafür. Für alles andere unter **Image des Containers** ein Image nennen, das auf Debian oder Ubuntu aufbaut. goose und Cortex Code brauchen eines, in dem sie installiert sind.

**Pakete.** npm, pip und die anderen Paketquellen sind erst erreichbar, wenn sie erlaubt sind, in der Unterhaltung oder unter **Netzwerk** in der Umgebung.

Einiges ist darin anders:

- Der Container ist ein Linux. Darin installierte Pakete, etwa `node_modules`, sind für Linux und laufen auf diesem Computer womöglich nicht. In einem eigenen Worktree hält eine Sitzung sie getrennt.
- Ein darin gestarteter Server öffnet sich nicht im Browser, und `git push` über SSH geht nicht.
- Ein Ordner mit einem eigenen Git-Repository darin, etwa ein Submodul, lässt sich dort nicht umbenennen oder löschen, ebenso wenig einer mit einer Datei, die eine Verbotsregel erfasst. Das von Hand tun.
- Ein AFK-Lauf hat einen Agenten in der Sandbox, sobald dieser dort im Projekt gearbeitet hat. Bleibt einer draußen, sagt es der Dialog des Laufs.

### Die Befehle des eingebauten Agenten

{{Unter der macOS-Sandbox|Im Container|Unter bubblewrap}} gilt für Befehle:

- Schreiben nur im Projekt, in seinen Caches und in temporären Dateien
- kein Lesen des Home-Ordners (außer gängiger Toolchains), von Shell-Startdateien oder der eigenen Konfiguration von git
- kein Schreiben in `.git/config`, Git-Hooks, verschachtelte `.git`- oder `.freeloop`-Ordner oder andere Dateien, nach denen Werkzeuge später handeln
- kein Umbenennen oder Löschen eines Ordners, in dem ein Git-Repository liegt
- standardmäßig nur {{das Netzwerk dieses Computers selbst|die in der Umgebung aufgeführten Hosts|das Netzwerk dieses Computers selbst}} erreichbar

{{Vor dem Verlassen der Sandbox kommt jedes Mal eine Rückfrage.|Aus dem Container kommt nichts heraus.|Vor dem Verlassen der Sandbox kommt jedes Mal eine Rückfrage.}} MCP-Server laufen außerhalb.

FreeLoop sieht nach, was Befehle im Projekt hinterlassen haben. Ein neues Git-Repository, das git ein Programm ausführen ließe, wird herausgenommen, und die Unterhaltung sagt, wo es liegt. Sie nennt auch andere neue Dateien, nach denen Werkzeuge handeln. Diese ansehen, bevor das Projekt anderswo geöffnet wird.

### Netzwerk und Ordner

**Netzwerk** lässt sich auf **Nur dieser Computer**, **Dieser Computer und die hier aufgeführten Hosts** oder **Keines** stellen. Mit einer Host-Liste muss ein Werkzeug den Proxy nutzen, den die Sandbox einrichtet. Ein Container erreicht diesen Computer nie, was auch eingestellt ist. Außerdem lassen sich weitere Ordner zum Lesen oder Schreiben hinzufügen.

> Keine Sandbox ist vollkommen. Ein Befehl kann weiterhin eine Datei schreiben, die später von Hand ausgeführt wird, etwa ein `Makefile`, daher den Diff lesen. Ein Agent, der in die Irre geführt wird, kann an die Hosts, die er erreicht, schicken, was er gelesen hat, und dort seine Anmeldung nutzen; daher nur wenige erlauben. Manche Hosts führen weiter, als FreeLoop sehen kann: Die Server von Google, PyPI und crates.io antworten auch für andere Websites. {{Außerhalb eines Containers erreicht Nur dieser Computer weiterhin alles andere, was auf diesem Computer lauscht.|Ein Container ist ein Linux, das sich alle Container dieses Computers teilen.|Ein Container teilt sich den Kernel dieses Computers, und außerhalb eines Containers erreicht Nur dieser Computer weiterhin alles andere, was auf diesem Computer lauscht.}}

## Docker

Für einen Devcontainer oder eine eigene Einrichtung. Jede Sitzung bekommt ihren eigenen Container, in dem der Projektordner unter demselben Pfad geteilt ist. Anders als „Sandbox“ erreicht er das ganze Internet, und seine Befehle fragen nach. Befehle und externe Agenten laufen darin, sehen also das Projekt und das Image, nicht die übrigen eigenen Dateien. Ein Ordner, in dem etwas liegt, das FreeLoop nie liest, etwa der Home-Ordner mit seinen SSH-Schlüsseln, lässt sich in Docker nicht verwenden.

- Ein Image angeben oder die `.devcontainer/devcontainer.json` des Projekts nutzen; dafür muss das Projekt vertrauenswürdig sein.
- Ein **Einrichtungsbefehl** läuft einmal, nachdem der Container erstellt wurde, und eine **Funktionsprüfung** vor jedem Sitzungsstart.
- Nötig ist Docker Desktop oder Colima mit der docker CLI.
- Git funktioniert darin, nur neue Worktrees kann ein Agent dort nicht anlegen. Für „Sandbox“ gilt das auch.
- Ein kleiner Container daneben bewacht die Dateien, die darin schreibgeschützt sind. Sein Image, auf dem auch die Sandbox aufbaut, wird einmal heruntergeladen, etwa 450 MB.

Die meisten externen Agenten brauchen Node.js im Image, wie `node:22-bookworm` es hat. Im Container jeder Sitzung fängt ein Agent neu an:

- Er wird dort einmal heruntergeladen, was einige Minuten dauern kann.
- Er ist nicht angemeldet. Im Tab **Terminal** der Sitzung auf **Anmelden** klicken, einmal je Sitzung. Die Anmeldung bleibt im Container und wird mit ihm gelöscht. Nimmt der Agent einen API-Schlüssel, erspart einer unter den Geheimnissen der Umgebung das.
- Codex CLI meldet sich mit einem Code an. Dafür zuerst in den Sicherheitseinstellungen von ChatGPT die Anmeldung per Gerätecode einschalten, oder die Administration des Workspace darum bitten.

> Ein Container ist kein Tresor. Er hat Netzwerkzugang, läuft als Benutzer des Images (oft root) und kann alles im geteilten Projektordner ändern. Schreibgeschützt sind der `.freeloop`-Ordner des Projekts, die Devcontainer-Dateien sowie `.git/config` und die Git-Hooks des Repositorys. Ändert ein Programm eine davon trotzdem, hält FreeLoop den Container an und meldet es. Die Datei wird wiederhergestellt, und was in einem Ordner dazukam, wird herausgenommen. Der Rest von `.git` bleibt beschreibbar, ebenso Hooks, die ein Projekt bei seinen Dateien hat, etwa in `.husky`; daher mit einem solchen Checkout im eigenen Terminal vorsichtig umgehen.

## SSH

Befehle laufen auf einer anderen Maschine, in einer Arbeitskopie, die mit dem Projekt auf diesem Computer synchron gehalten wird. Als **Host** entweder einen Namen aus `~/.ssh/config` oder `user@host` eingeben.

Vorher einmal in einem Terminal `ssh` zu diesem Host ausführen und seinen Fingerabdruck prüfen, denn FreeLoop akzeptiert keinen Host-Schlüssel von sich aus. Die Anmeldung läuft über die eigenen Schlüssel und den ssh-Agenten; FreeLoop liest sie nie.

Der anderen Maschine wird nicht vertraut:

- Geheimnisse, Dateien, die unter eine Verbotsregel fallen, was das Projekt ignoriert und die Dateien von Git-Submodulen werden nicht dorthin kopiert.
- Nur reguläre Dateien kommen zurück. Einstellungen, nach denen dieser Computer oder ein Agent handeln würde, etwa `.git`, `.claude` und `AGENTS.md`, kommen nicht zurück.
- Andere Änderungen kommen sehr wohl zurück, daher vor dem Ausführen von irgendetwas den Diff lesen.
- Der Code sowie die Variablen und Geheimnisse dieser Umgebung gehen an diese Maschine.

Wenn die Verbindung abbricht oder ein Befehl mehr ändert, als auf einmal zurückkommt, macht der nächste Befehl damit weiter. Startet die Sitzung neu, bevor alles hier ist, bleibt die alte Arbeitskopie auf der Maschine liegen, und eine Meldung sagt, wo.

Nur eine Maschine nehmen, deren Verlust verkraftbar ist. Bisher funktioniert eine SSH-Umgebung nur mit dem eingebauten Agenten.

## Variablen und Geheimnisse

- **Variablen** sind ein `KEY=value` pro Zeile und werden der Umgebung jedes Befehls hinzugefügt.
- **Geheimnisse** kommen über **Geheimnis hinzufügen** dazu. Sie werden in {{dem macOS-Schlüsselbund|der Windows-Anmeldeinformationsverwaltung|dem Schlüsselbund des Systems}} gespeichert, Befehlen beim Start als Variablen übergeben und aus Transkripten entfernt.

Das Entfernen erfasst Werte, die FreeLoop kennt. Text, den ein Modell bereits erhalten hat, ändert sich nicht; ein Geheimnis, das ein Befehl ausgibt, kann also das Modell erreichen.

Eine von Hand in ihrer YAML-Datei bearbeitete Umgebung wartet auf Freigabe unter Einstellungen → Berechtigungen, bevor eine Sitzung sie nutzen kann.
