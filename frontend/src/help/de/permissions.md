# Berechtigungen und die Richtlinie

Wie FreeLoop entscheidet, was ein Agent tun darf, und wie sich das ändern lässt.

## Wie eine Anfrage geprüft wird

Jedes Lesen und Bearbeiten einer Datei, jeder Befehl und jeder Werkzeugaufruf geht an eine einzige Berechtigungsprüfung, beim eingebauten Agenten wie bei externen Agenten. Sie prüft geschützte Pfade, Verbotsregeln, den Modus und Erlaubnisregeln, in dieser Reihenfolge, und legt alles zur Entscheidung vor, was keine davon klärt.

Nichts wird freigegeben, weil die Zeit abgelaufen ist. Jede Entscheidung steht im Transkript, mit dem, der sie getroffen hat.

> Ein externer Agent wie Claude Code führt manche Werkzeuge in seinem eigenen Prozess aus. Was er ohne Rückfrage tut, erreicht FreeLoop nie.

## Einen Modus wählen

Das Modusmenü neben dem Nachrichtenfeld zeigt den aktuellen Modus.

| Modus | Was er tut |
| --- | --- |
| **Fragen** | Lesen im Projekt läuft ohne Rückfrage. Änderungen und Befehle fragen nach, außer eine Regel entscheidet. |
| **Änderungen annehmen** | Änderungen im Projekt laufen ohne Rückfrage. Befehle fragen weiterhin nach, ebenso Änderungen an Dateien, nach denen andere Programme später handeln, etwa `AGENTS.md` oder `.github`. |
| **Planen** | Nur Lesen. Der Agent schlägt einen Plan zur Freigabe vor; alles andere wird bis dahin abgelehnt. |
| **Automatisch** | Der Agent gibt selbst frei. Nur manche Agenten bieten das, und FreeLoop sieht nur, wonach sie noch fragen. |
| **Umgehen** | Aufrufe laufen ohne Rückfrage. Geschützte Pfade, Verbotsregeln und Hook-Befehle gelten weiterhin. |

> Neue Sitzungen starten in Fragen, Änderungen annehmen oder Planen. Automatisch oder Umgehen wird innerhalb einer Sitzung gewählt, und nur in einem vertrauenswürdigen Projekt. Umgehen setzt zuerst **Umgehungsmodus für Sitzungen wählbar machen** unter Einstellungen → Berechtigungen voraus. Ein Befehl, der eine Sandbox verlässt, fragt jedes Mal nach, auch im Umgehungsmodus.

**Subagenten.** Der eingebaute Agent kann eine Aufgabe an einen Subagenten übergeben. Dieser läuft mit dem Modell der Sitzung und in ihrem Modus, oder in Fragen, wenn die Sitzung in Automatisch oder Umgehen ist. Bitten Sie den Agenten um Subagenten mit einem anderen Modell oder um solche, die ohne Rückfrage arbeiten, zeigt er Ihnen ein Formular: Sie wählen das Modell und den Modus, in dem seine Subagenten von da an laufen, bis er erneut fragt oder FreeLoop neu startet. Umgehen wird nur angeboten, wo Sie es für eine Sitzung wählen könnten, und solange die Sitzung plant, lesen ihre Subagenten nur.

## Regeln

Eine Regel nennt ein Werkzeug und optional einen Befehl oder Pfad und erlaubt oder verbietet ihn. Globale Regeln kommen aus Einstellungen → Richtlinie oder von **Immer: überall** und liegen in `rules.yaml`. **Immer: diese Sitzung** speichert eine Regel, die mit der Sitzung endet. Auch Umgebungen, Profile und vertrauenswürdige Projekte können Regeln mitbringen, doch die Regeln eines Projekts können nur verbieten.

![Die Seite Richtlinie, mit einer Prüfung und drei Verbotsregeln](policy)

- Eine Verbotsregel hat auf jeder Ebene und in jedem Modus Vorrang, auch beim Umgehen.
- Eine Erlaubnisregel hebt weder den Planmodus noch geschützte Pfade auf.
- Eine Verbotsregel auf einen Pfad, die `write_file` oder `edit_file` nennt, gilt für beide und für die Änderungen eines externen Agenten, die als `edit_file` beurteilt werden. Eine Erlaubnisregel gilt nur für das Werkzeug, das sie nennt.
- Eine Shell-Regel, die auf ein Leerzeichen und `*` endet, etwa `git push *`, passt auf ein Präfix und gibt nur einen einzelnen einfachen Befehl frei, nie eine Kette, Pipe oder Umleitung. Das Gleiche gilt für `*` allein, das auf jeden Befehl passt. An jeder anderen Stelle steht das `*` nur für sich selbst: `git push*` stoppt keinen Push, und FreeLoop weist bei einer solchen Regel darauf hin.
- Eine Shell-Verbotsregel passt auf die Wörter, die die Shell ausführt: `git "push"`, `git p\ush`, `noglob git push`, `eval "git push"` und `sh -c 'git push'` sind alle `git push`, und Flag-Buchstaben gelten als Menge: Eine Regel auf `rm -rf *` stoppt auch `rm -fr`, `rm -r -f`, `rm -rfv` und `rm --recursive --force`. Eine Regel, die auf `*` endet, findet ihre Flags überall im Befehl: `git push --force *` stoppt auch `git push origin main --force` und `git push -f origin`. Eine lange Option ist ein eigenes Wort, `--force-with-lease` braucht also eine eigene Regel.
- Ein Befehl, der sein Programm oder seinen Unterbefehl erst bei der Ausführung zusammensetzt, etwa `$a push` oder `git "$sub"`, lässt sich nicht mit einer Verbotsregel vergleichen. Solange eine Shell-Verbotsregel gelten könnte, gibt ihn keine Erlaubnisregel frei (es wird gefragt) und der Umgehungsmodus lehnt ihn ab. Auch in der Sandbox, wo andere Befehle ohne Rückfrage laufen, wird bei ihm gefragt, ebenso bei einem Befehl mit einer Variablen, die ein Wort oder ein Flag der Regel sein könnte, etwa `rm -f "$x"` bei einer Regel auf `rm -rf *`. Der Umgehungsmodus führt diesen aus: Ein Wort oder ein Flag aus einer Variablen sieht er nicht.
- Eine Verbotsregel für ein MCP-Werkzeug, etwa `mcp__github__delete_*`, gilt auch für externe Agenten. `mcp__github__*` sperrt den ganzen Server, und ein externer Agent erhält ihn dann gar nicht erst. Eine Erlaubnisregel für ein MCP-Werkzeug gilt nur für den eingebauten Agenten.
- Gemini CLI und Copilot CLI sagen nicht, nach welchem MCP-Werkzeug sie fragen. Solange eine Verbotsregel eines nennt, wird bei jedem ihrer MCP-Aufrufe gefragt, und der Umgehungsmodus lehnt ihn ab. Codex und Copilot CLI führen ein Werkzeug ohne Nachfrage aus, wenn sein Server es als nur lesend kennzeichnet; das verhindert nur, den ganzen Server zu sperren.
- Gemini CLI nennt den Befehl, nach dem es fragt, nicht so, dass die Regeln ihn lesen können. Bei jedem seiner Befehle wird gefragt, unabhängig von den Erlaubnisregeln, und der Umgehungsmodus lehnt ihn ab, solange es eine Verbotsregel für Befehle gibt.
- Was die Einstellungen von Claude Code, Gemini CLI und OpenCode erlauben, die eigenen oder die eines vertrauenswürdigen Projekts, zählt hier nicht: Es wird gefragt, bis eine Regel in FreeLoop es erlaubt. **Aus Claude Code importieren…** in Einstellungen → Daten kopiert die eigenen Regeln von dort. Was die Einstellungen von Claude Code verbieten, gilt weiterhin. Bei dem, was die von Gemini CLI oder OpenCode verbieten, wird stattdessen gefragt, und der Umgehungsmodus erlaubt es; dafür auch in FreeLoop eine Verbotsregel anlegen.
- goose fragt nicht nach einem Werkzeug, das in goose selbst auf „immer erlauben“ steht; dafür gilt also keine Regel. Ein Skript im Code Mode von goose und ein Subagent, der aus einem Rezept oder mit einem anderen Agenten als Anbieter gestartet wird, können Befehle ausführen, nach denen es nicht fragt: Solange es eine Verbotsregel für Befehle gibt, wird bei jedem davon gefragt, und der Umgehungsmodus lehnt ihn ab.
- goose kann einen anderen Agenten als Anbieter ausführen, etwa Claude Code oder Copilot CLI. Es sagt nicht, nach welcher Art von Aufruf dieser fragt; daher wird bei jedem gefragt, unabhängig von den Erlaubnisregeln, und der Umgehungsmodus lehnt ihn ab. Mit `gemini-cli`, `cursor-agent`, `pi-acp` oder `codex` als Anbieter würde niemand gefragt, deshalb startet goose dann nicht: mit `goose configure` einen anderen Anbieter wählen oder Gemini CLI oder Codex selbst in FreeLoop starten.

Auf einer Freigabekarte speichert **Immer erlauben** eine Regel für genau diesen Befehl oder Pfad. Kann eine Regel den Aufruf nicht abdecken, etwa bei einem Aufruf auf mehrere Dateien, wird er einmal erlaubt und nichts gespeichert. Dasselbe gilt für **Immer: überall** bei einem Befehl, der etwas enthält, das wie ein Passwort oder ein Token aussieht und in einer Regel in `rules.yaml` stehen bliebe; die Karte sagt das vor der Wahl, und Einstellungen → Richtlinie markiert eine solche früher gespeicherte Regel. Die anderen Antworten sind **Einmal erlauben** und **Ablehnen**. Die Tastenkürzel sind ⌘↩, ⌘⇧↩ und ⌘⇧⌫.

> Eine Verbotsregel kann nicht aufhalten, was ein externer Agent ohne Rückfrage tut, denn das erreicht FreeLoop nie. Das gilt für alles, was die Regeln von Codex erlauben (die eigenen in `~/.codex/rules` und die eines vertrauenswürdigen Projekts), und für Befehle, von denen ein Agent weiß, dass sie nur lesen, etwa `ls`. Einstellungen → Richtlinie führt es für jeden Agenten auf. Claude Code ist die Ausnahme: Es bekommt die Verbotsregeln beim Start, sie gelten also auch in seinem Automatikmodus.

In einem vertrauenswürdigen Projekt gilt eine neue Verbotsregel für Befehle bei Claude Code sofort. Eine für Dateien oder MCP-Werkzeuge gilt für das, was es ohne Rückfrage tut, sobald es neu startet: dafür **Agenten im Leerlauf neu starten** im Tab **Einstellungen** der Sitzung verwenden. Dasselbe gilt für eine entfernte Verbotsregel. Ein Aufruf, den Claude Code so selbst ablehnt, erscheint in der Sitzung als fehlgeschlagen.

## Geschützte Pfade und geheime Dateien

Manche Orte werden nie gelesen oder beschrieben, in keinem Modus, egal was eine Regel sagt. Dazu gehören `~/.ssh`, `~/.aws`, die {{Schlüsselbunddateien|Dateien mit Anmeldeinformationen|Schlüsselbunddateien}}, Browserdaten, die Anmeldedateien anderer Werkzeuge und der Datenordner von FreeLoop. Einstellungen → Richtlinie listet sie unter **Geschützte Pfade** auf.

Einen eigenen Pfad schützt der Tab **Einstellungen** der Sitzung im rechten Bereich, das Zahnrad: unter Berechtigungen mit **Schützen**, für diese Sitzung oder für alle Sitzungen. Das speichert eine Verbotsregel für jedes Werkzeug auf dem Pfad und allem darunter, die in jedem Modus gilt, auch im Umgehungsmodus, und in der Sandbox; **Entfernen** nimmt sie wieder weg. Die eingebauten lassen sich nicht entfernen.

In einem Projekt:

- Agenten schreiben nie in `.git` oder `.freeloop` und nie außerhalb des Projekts.
- Lesen außerhalb des Projekts fragt nach.
- Auch das Lesen einer Datei, deren Name auf Geheimnisse hinweist, etwa `.env`, fragt nach, außer eine Erlaubnisregel deckt es ab oder die Sitzung ist im Umgehungsmodus. Eine Suche über einen Ordner lässt solche Dateien aus und sagt, welche, außer man nennt sie im Pfad oder im Include; das fragt nach.

> Diese Prüfungen gelten für die Datei-Werkzeuge. Ein freigegebener Shell-Befehl läuft mit den Rechten des eigenen Kontos, außer die Umgebung hat eine Sandbox.

Eine Sitzung kann in mehr Ordnern arbeiten als ihrem eigenen, etwa in einer App und ihrer Bibliothek. Im Tab **Einstellungen** der Sitzung öffnet **Ordner hinzufügen…** unter Ordner die Ordnerauswahl des Systems; die Sitzung liest und schreibt dann in diesem Ordner wie in ihrem Projekt, nach denselben Regeln: nie in sein `.git` oder `.freeloop`, und Dateien mit Geheimnissen fragen nach. **Entfernen** nimmt ihn wieder weg, und **Für dieses Projekt merken** gibt den Ordner auch den nächsten Sitzungen des Projekts; die Liste liegt in den Daten von FreeLoop, nie im Projekt. Die `AGENTS.md` des Ordners wird nur gelesen, wenn er ein vertrauenswürdiges Projekt ist. Git, der Tab Diff, Prüfpunkte und `@`-Erwähnungen bleiben beim eigenen Ordner der Sitzung. In der Sandbox schreiben auch Befehle dort, mit denselben geschlossenen Ordnern. Ein externer Agent wie Claude Code erfährt beim Start von den Ordnern, wo er sie aufnehmen kann, und eine Änderung erreicht ihn bei seinem nächsten Start. In Docker wird der Ordner im Container der Sitzung eingebunden, der beim nächsten Start der Sitzung damit neu erstellt wird. Eine Sitzung über SSH kann keinen weiteren Ordner aufnehmen und sagt, warum.

## Hook-Befehle

Ein Hook-Befehl ist ein Shell-Befehl, der an einem bestimmten Punkt einer Sitzung läuft. Unter Einstellungen → Berechtigungen, bei **Hook-Befehle**, **Hook-Befehl hinzufügen** wählen, dann **Start der Sitzung**, **Vor einem Werkzeugaufruf**, **Vor einer Rückfrage** oder **Nach einem Werkzeugaufruf** auswählen und **Speichern** drücken. Das Standard-Zeitlimit beträgt 30 Sekunden.

![Umgehungsmodus und Hooks unter Einstellungen → Berechtigungen](permission-settings)

Der Hook-Befehl bekommt das Ereignis als JSON auf der Standardeingabe, und sein Exit-Code entscheidet:

- 0 lässt weitermachen.
- 2 blockiert, mit der Standardfehlerausgabe als Grund. Ein blockierter Aufruf wird abgelehnt, ein blockierter Sitzungsstart beendet die Sitzung. „Nach einem Werkzeugaufruf“ läuft erst, wenn der Aufruf erledigt ist, daher zeigt 2 dort nur seinen Einwand.
- Alles andere, ein abgelaufenes Zeitlimit oder ein Hook-Befehl, der nicht starten kann, ist ein Fehlschlag. Schlägt ein Wächter-Hook (Vor einem Werkzeugaufruf oder Vor einer Rückfrage) fehl, fragt der Aufruf nach, auch wo der Modus oder eine Erlaubnisregel ihn erlaubt hätte. Andere Hook-Befehle melden den Fehlschlag, und die Sitzung läuft weiter.

> Ein Hook-Befehl kann einen Aufruf blockieren, aber nie freigeben. Die Hook-Befehle eines Projekts in `.freeloop/hooks.yaml` laufen erst, wenn dem Projekt vertraut wird, und nur in der Fassung, die dabei zu sehen war oder seitdem freigegeben wurde.

## Eine Entscheidung prüfen und Wartendes freigeben

Unter Einstellungen → Richtlinie beurteilt **Wäre das erlaubt?** einen Befehl, eine Änderung, einen Lese- oder Abrufvorgang oder ein MCP-Werkzeug, ohne etwas auszuführen. Ort, Modus und Aktion wählen, Befehl, Pfad, URL oder Werkzeug eingeben und **Prüfen** drücken, um das Urteil und seine Begründung zu sehen.

Ein Hook-Befehl, eine Erlaubnisregel, eine Umgebung, eine Agent-Vorlage, eine Einstellung, eine Wahl des Token-Optimierers oder eine MCP-Server-Adresse, die außerhalb der App hinzugekommen ist, etwa aus einer wiederhergestellten Sicherung oder durch Bearbeiten von Hand, bewirkt nichts, bis sie unter **Wartet auf Freigabe** in Einstellungen → Berechtigungen freigegeben wird. Die Hook-Befehle, die Worktree-Skripte (`.freeloop/worktree.yaml`) und die Prüfung (`.freeloop/check.yaml`) eines vertrauenswürdigen Projekts warten erneut, wenn sie sich ändern. Nur freigeben, was bekannt ist. Verbotsregeln brauchen keine Freigabe und gelten sofort.
