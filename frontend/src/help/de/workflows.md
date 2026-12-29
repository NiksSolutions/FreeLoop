# Arbeitsabläufe

In Stufen arbeiten: den Entwurf klären, aufschreiben, in Scheiben schneiden und die unbeaufsichtigten Teile Agenten überlassen.

## Was ein Arbeitsablauf ist

Ein Arbeitsablauf gibt einer Sitzung Slash-Befehle, einen je Stufe. Der eingebaute, **Plan, slice, run AFK**, folgt der Arbeitsweise mit Agenten von Matt Pocock:

| Befehl | Was passiert |
| --- | --- |
| `/grill <brief>` | Der Agent stellt Fragen zum Briefing, eine nach der anderen, jede mit der Antwort, die er vorschlägt. Im Modus „Planen“, also wird nichts geschrieben. |
| `/prd` | Er schreibt den geklärten Entwurf als PRD nach `backlog/prds/`. |
| `/slice` | Er teilt das PRD in Issues in `backlog/issues/` auf: dünne Scheiben durch alle Schichten, jede als AFK oder Mensch markiert, mit dem, was sie blockiert. Dann committet er sie. |
| `/afk` | Öffnet den Dialog für den AFK-Lauf. |
| `/review` | Ein zweiter Agent prüft die Änderungen dieser Sitzung, nur lesend. |
| `/cleanup` | Räumt erledigte Issues und PRDs aus dem Projekt. |

Jeder Werkzeugaufruf geht weiterhin durch die Richtlinie, in jeder Stufe.

## Einen starten

1. **Einstellungen → Arbeitsabläufe** öffnen und auf **Fähigkeiten installieren** klicken. Die Fähigkeiten der Stufen kommen in den eigenen Fähigkeitenspeicher von FreeLoop, mit vermerkter Herkunft. Nach `~/.claude` oder ins Projekt wird nichts geschrieben.
2. In einer Sitzung den Arbeitsablauf in der Liste neben dem Optimierer wählen, oder für eine neue Sitzung in der Palette (⌘K) **Arbeitsablauf starten…** wählen.
3. `/` tippen, um die Stufen zu sehen.

![Die Seite Arbeitsabläufe](workflows)

**Für neue Sitzungen** auf der Seite Arbeitsabläufe legt eine Vorgabe fest, und ein Profil kann eine eigene wählen. **Aus** gewinnt auf beiden Seiten.

## Das Backlog

Issues sind Markdown-Dateien, die die Agenten schreiben und die App liest, nur in einem vertrauenswürdigen Projekt:

![Das Board mit dem Backlog eines Projekts](board)

```
---
title: Search drafts
status: open        # open or done
type: afk           # afk: an agent may do it alone; human: it needs you
blockedBy: [001-store-a-draft]
---
```

Das **Board** zeigt eine Zeile für jedes vertrauenswürdige Projekt mit Backlog, mit einer Karte für jedes Issue in vier Spalten: **Backlog**, **In Arbeit**, **In Prüfung** und **Erledigt**. Eine Karte zeigt Titel, Nummer, ob ein Agent (AFK) oder ein Mensch sie erledigt, und worauf sie wartet. Das **Backlog** nennt zuerst, was **Bereit für einen Agenten** ist, dann, was **Von Hand zu erledigen** ist, dann, was **Blockiert** ist. Ein Issue, das die App nicht lesen kann, zählt als eines für einen Menschen. Ein Projekt mit Backlog-Ordner, dem noch nicht vertraut wird, zeigt eine Zeile mit der Schaltfläche **Projekt vertrauen**; aus seinem Ordner wird nichts gelesen, bis ihm vertraut wird. Gibt es nirgends ein Backlog, sagt das Board das und bietet **Workflow starten…** an. Wo jedes Issue steht, ergibt sich aus seiner Datei und dem Lauf; Karten werden nicht von Hand verschoben. Gewöhnliche Sitzungen sind nicht darauf: Sie stehen in der Seitenleiste.

**Issue hinzufügen** oben in der Spalte Backlog einer Zeile schreibt ein neues Issue als nächste Datei des Backlogs. Ein Klick auf eine Karte öffnet ihren Bereich: den Text des Issues, seine Datei, worauf es wartet und was es aufhält, und die Sitzungen, die daran gearbeitet haben; jede davon lässt sich öffnen. Von dort aus geht:

- **Daran arbeiten…** öffnet eine eigene Sitzung zu dem Issue; so wird ein Issue für einen Menschen erledigt. Ihre erste Nachricht steht zum Durchsehen im Eingabefeld.
- **Als erledigt markieren** oder **Wieder öffnen**.
- **Bearbeiten** ändert Titel, wer es erledigt, worauf es wartet, und den Text.
- **Löschen**, sofern kein anderes offenes Issue darauf wartet.

Jede Änderung ist ein eigener Commit, den die Git-Historie behält. Solange ein Lauf das Issue hat oder es in einem noch nicht zusammengeführten Branch erledigt hat, sind die Schaltflächen aus, und der Bereich sagt, warum.

Braucht ein Agent, der an einem Issue arbeitet, eine Antwort, bleibt seine Karte in **In Arbeit** mit einer deutlichen Markierung **Wartet auf eine Entscheidung**, und die Anfrage, eine Freigabe oder eine Frage, steht auf der Karte: Sie lässt sich dort beantworten, oder mit **Zugehörige Sitzung öffnen**. Der Kopf des Boards zählt solche Issues, und ein Klick darauf führt zum ersten.

In **In Prüfung** steht ein Issue auf **Agent prüft**, solange der zweite Agent es liest, und auf **Bereit für die QA**, wenn die eigene Prüfung dran ist: Die Karte zeigt den Anfang der Antwort aus dem Review. **QA erledigt** verschiebt sie nach **Erledigt**; **Zurückgeben…** lässt das Issue noch einmal erledigen, siehe unten. Hält ein Lauf bei einem Issue an, geht es mit einem roten Hinweis auf den Grund zurück ins **Backlog**, bis der nächste Lauf startet.

**Erledigt** zeigt die letzten fünf Issues eines Projekts, die neuesten zuerst; **Alle … zeigen** zeigt den Rest. Der Pfeil neben dem Projektnamen klappt seine Zeile ein, und sie bleibt eingeklappt, nur eine Zeile mit einem wartenden Issue öffnet sich von selbst. Bei mehreren Projekten zeigt die Liste im Kopf eines davon oder alle.

**Erledigte archivieren** entfernt erledigte Issues und PRDs, deren Issues alle erledigt sind, in einem eigenen Commit, damit spätere Agenten nicht von veralteten Dokumenten in die Irre geführt werden. Die Git-Historie behält sie: `git log -- backlog/` listet sie auf, und `git show` holt eines zurück.

## Die AFK-Issues ausführen

**AFK-Issues ausführen…** auf dem Board, `/afk` oder **AFK-Issues ausführen: <Projekt>** in der Palette öffnet den Dialog für den Lauf. Er zeigt die zu erledigenden Issues, die Profile für sie und ihre Reviews und die Befehle, die der Lauf brauchen wird: seine eigenen Git-Befehle und die Tests und Prüfungen des Projekts.

- Issues, die dieser Lauf auslassen soll, lassen sich abwählen. Der Dialog sagt, wenn ein ausgewähltes auf ein abgewähltes wartet.
- **Für die Sitzungen dieses Laufs erlauben** lässt diese Befehle ohne Rückfrage laufen, nur in den Sitzungen des Laufs. Alles andere fragt weiterhin und wartet in **Braucht Aufmerksamkeit** auf eine Antwort.
- Der Lauf bearbeitet ein Issue nach dem anderen, jedes in einer neuen Sitzung, in einem eigenen Git-Worktree und Branch. Der eigene Checkout bleibt, wie er ist. Er kann auch mehrere gleichzeitig bearbeiten; siehe unten.
- Ein Issue ist erledigt, wenn seine Datei `status: done` sagt. Dann committet der Lauf, was übrig ist, und ein zweiter Agent prüft es, bevor das nächste Issue beginnt.
- In einem Projekt mit einer **Prüfung** (siehe **Sitzungen und Bereiche**) ist das Issue erst erledigt, wenn auch sie besteht. Der Dialog nennt die Prüfung des Projekts oder bietet dessen eigene Befehle zur Auswahl an, etwa `make test`. Ein Fehlschlag geht zuerst an die Sitzung des Issues zurück; schlägt die Prüfung nach dem letzten Versuch weiter fehl, ist das Issue wieder offen.
- Erreicht Claude Code mitten in einem Issue, einem Review oder einem Merge ein Limit des Kontos, wartet der Lauf, bis es zurückgesetzt wird, auch bei einem Wochenlimit, und macht dann in derselben Sitzung weiter. Das Board sagt, welches Limit es ist und wann es zurückgesetzt wird. Damit der Lauf weitergeht, muss FreeLoop offen und der Computer wach sein. Andere Agenten sagen nicht, wann sie ein Limit erreichen; dort hält der Lauf an.
- Der Computer schläft nicht von selbst ein, solange ein Lauf arbeitet oder auf ein Limit wartet, das innerhalb von sechs Stunden zurückgesetzt wird. Das Zuklappen kann ihn trotzdem schlafen legen; der Lauf macht dann weiter, sobald er aufwacht. **Diesen Computer wach halten, solange ein Lauf arbeitet** unter Einstellungen → Workflows schaltet das ab.
- Er hält an, wenn kein AFK-Issue bereit ist, bei seiner Obergrenze, wenn ein Budget erreicht ist, wenn eine Sitzung endet, ohne ihr Issue als erledigt zu markieren, oder wenn die Prüfung eines Issues weiter fehlschlägt. **Pausieren** und **Stoppen** sind auf dem Board.

> Das Backlog muss zuerst committet sein: Der Lauf startet vom letzten Commit.

Ein Zeitplan kann einen Lauf über Nacht starten: Unter **Einstellungen → Zeitpläne** bei **Startet** die Option **Einen AFK-Lauf des Backlogs** wählen.

### Mehrere Issues gleichzeitig

Steht **Issues gleichzeitig** im Dialog des Laufs über 1, höchstens bei **Gleichzeitig** unter Einstellungen → Workflows, bearbeitet der Lauf so viele nicht blockierte Issues nebeneinander.

- Jedes Issue bekommt einen neuen eigenen Worktree und Branch, ausgehend vom Branch des Laufs. Der Branch des Laufs gehört zu einer Sitzung namens **AFK run: <Projekt>**, die selbst nichts bearbeitet.
- Ist ein Issue erledigt und geprüft, kommt es in den Branch des Laufs. Kam nichts dazwischen, rückt die App den Branch vor. Sonst führt eine Merge-Sitzung es zusammen, löst Konflikte auf und führt die Tests aus, und die Prüfung des Projekts muss bestehen; die Karte sagt **Wartet auf den Merge**, dann **Wird in den Lauf zusammengeführt**.
- Erst dann ist das Issue **Bereit für die QA**, und erst dann starten die Issues, die es blockiert hat. Seine Sitzung wird archiviert; das entfernt ihren Worktree und behält ihren Branch.
- Der Dialog bietet `git merge *` mit den anderen Befehlen zum Erlauben an. Ohne das fragt die Merge-Sitzung und wartet auf der Karte des Issues.
- Nach einem Fehler läuft der Lauf aus: Er startet nichts Neues, lässt die laufenden Issues fertig werden und zusammenführen, hält dann an und sagt, warum. **Stoppen** beendet ihn sofort, samt seinen Sitzungen.

> Mehrere gleichzeitig kosten mehr als eines nach dem anderen: Jeder Worktree führt die Einrichtung des Projekts aus, und jeder Merge ist eine Sitzung. Die Kosten des Laufs sagen, wie viel davon Zusammenführen war.

## Das Ergebnis per QA prüfen

Jedes fertige Issue wartet in **Braucht Aufmerksamkeit** als **Bereit für QA**, mit der Antwort aus dem Review. Die Änderung ausprobieren und dann auf der Karte, in **Braucht Aufmerksamkeit** oder unter **Lauf anzeigen** antworten:

- **QA erledigt**, wenn alles stimmt.
- **Zurückgeben…**, wenn nicht, mit dem, was noch nicht stimmt. Das kommt ans Ende der Datei des Issues, und ein Agent erledigt es noch einmal im Branch des Laufs, mit einem eigenen Review. Ein beendeter Lauf geht dafür weiter. Ist der Worktree des Laufs weg und sein Branch zusammengeführt, ist das Issue stattdessen wieder im Backlog offen, für den nächsten Lauf.

Sind alle Issues eines beendeten Laufs geprüft, bietet seine Zeile auf dem Board **Branch des Laufs zusammenführen** an, und zwar in den Branch, auf dem der Checkout steht. Ein Merge mit Konflikten wird rückgängig gemacht. Bis dahin startet in dem Projekt kein weiterer Lauf: Er würde vom Checkout ausgehen, ohne diese Arbeit. **Sitzung des Laufs öffnen** daneben zeigt die Änderungen im Tab „Diff“ und bietet dort auch einen Pull Request an.

## Eigene hinzufügen

Eine Datei in den Ordner `workflows` des Datenordners legen. Sie läuft erst, nachdem sie auf der Seite Arbeitsabläufe mit **Freigeben** freigegeben ist, und jede Änderung an der Datei braucht eine neue Freigabe. Ein Arbeitsablauf kann das Fragen nie abschalten. `atOnce` unter `afk` legt fest, an wie vielen Issues sein Lauf gleichzeitig arbeitet.
