# Sitzungen und Bereiche

In einer Sitzung arbeiten, viele davon in Ordnung halten und mehrere nebeneinander sehen.

## Eine Sitzung starten

In der Seitenleiste **Neue Sitzung** wählen, oder ⌘K drücken und sie dort auswählen. Im Nachrichtenfeld:

![Eine Sitzung, links die Sitzungen, rechts der geöffnete Bereich](session)

- Enter sendet, Shift+Enter fügt eine Zeile hinzu.
- `@` hängt eine Datei aus dem Projekt an.
- `/` listet Befehle auf: die Modi und was der Agent anbietet.
- Dateien auf die Sitzung ziehen oder **Dateien anhängen** nehmen, um sie anzuhängen: Bilder gehen als Bilder an das Modell, kurzer Text kommt in die Nachricht, und alles Größere oder was kein Text ist, bis 500 MB, wird in den Ordner `.freeloop-attachments` des Projekts kopiert, den git übergeht, und der Agent liest es dort. Eingefügte Dateien kommen in die Nachricht und müssen daher Bilder oder kurzer Text sein.

Während eine Runde läuft, wartet eine neue Nachricht in einer Warteschlange, bis die Runde endet. **Stoppen** beendet die Runde. Claude Code beginnt manchmal auch von selbst eine Runde, etwa wenn ein Befehl fertig ist, den er weiterlaufen ließ; im Gespräch steht dann, dass der Agent von selbst weitergemacht hat.

## Freigaben beantworten

Will der Agent etwas tun, worüber die Richtlinie nicht entscheidet, erscheint eine Karte mit dem Befehl oder den Dateien. **Einmal erlauben**, **Immer erlauben** oder **Ablehnen** wählen, auf Wunsch mit einer Notiz für den Agenten.

![Eine Freigabekarte im Gespräch](approval)

> **Immer erlauben** speichert eine Regel. Das Menü daneben legt fest, ob sie für diese Sitzung oder überall gilt.

## Zurückgehen oder abzweigen

Auf eine der eigenen Nachrichten zeigen:

- **Bis hier zurückspulen** setzt die Dateien und das Gespräch auf den Stand vor dieser Nachricht zurück und legt die Nachricht wieder ins Feld. Vorher kommt eine Rückfrage. Zurückgesetzt wird der ganze Ordner: Solange in einer anderen Sitzung im selben Ordner eine Runde läuft, ist das nicht möglich, und eine Sitzung dort, die seitdem Dateien geändert hat, bekommt einen Hinweis in ihrem Gespräch.
- **Hier abzweigen** startet eine neue Sitzung mit dem Gespräch bis zu dieser Nachricht.

Ist der Kontext zu 80 % voll, fasst **Kontext verdichten** im Kopf das Gespräch zusammen, damit jede Nachricht weniger sendet.

## Die Arbeit am Ende einer Runde prüfen

Ein Projekt kann eine **Prüfung** haben: einen Befehl, der zeigt, ob die Arbeit hält, etwa `make test`. Beendet ein Agent eine Runde, in der sich Dateien geändert haben, führt FreeLoop die Prüfung selbst aus. „Fertig“ ist damit mehr als das Wort des Agenten. Das ist bei jedem Agenten gleich.

Festgelegt wird sie im Formular für neue Sitzungen eines vertrauenswürdigen Projekts, mit **Prüfung hinzufügen…**:

- **Befehl** läuft dort, wo auch die Befehle der Sitzung laufen. Jeder Exit-Code außer 0 ist ein Fehlschlag.
- **Versuche** legt fest, wie oft ein Fehlschlag je gesendeter Nachricht an den Agenten zurückgeht: 3-mal, wenn nichts anderes eingetragen ist. Jeder Versuch ist eine Runde des Agenten und kostet so viel. 0 zeigt nur das Ergebnis.
- **Minuten** legt fest, wie lange der Befehl dauern darf: 10, wenn nichts anderes eingetragen ist. Eine Prüfung, die zu lange dauert, wird angezeigt und nicht zurückgegeben.

![Eine Prüfung, die fehlschlug, an den Agenten zurückging und dann bestand](check)

Das Gespräch zeigt jede Prüfung, wie sie ausging und das Ende ihrer Ausgabe. Bis die Prüfung vorbei ist, gilt die Sitzung als beschäftigt, und **Stoppen** beendet sie. Eine Runde, die keine Datei geändert hat, fehlschlug oder angehalten wurde, hat keine Prüfung.

Für eine einzelne Sitzung lässt sie sich im Tab **Einstellungen** des rechten Seitenbereichs ausschalten: **Nach jeder Runde ausführen, die Dateien geändert hat** abwählen.

Ein Projekt kann seine eigene Prüfung in `.freeloop/check.yaml` mitbringen. Was in FreeLoop festgelegt ist, hat Vorrang.

> Eine Prüfung weiß nur, was ihr Befehl testet. Sie bemerkt keinen Test, den der Agent abgeschwächt hat, damit sie besteht; das Review eines zweiten Agenten liest die Änderungen und kann es sehen. Und sie läuft ohne Rückfrage, mit den Tests und Build-Dateien, wie der Agent sie hinterlassen hat.

## Sitzungen mit Worktrees trennen

**In einem eigenen Git-Worktree und Branch arbeiten** im Formular für eine neue Sitzung gibt der Sitzung einen eigenen Checkout, damit Sitzungen im selben Projekt nicht dieselben Dateien bearbeiten. Dafür muss das Projekt vertrauenswürdig sein.

Um die Arbeit zurückzuholen, sie committen und dann im Tab „Diff“ **Zusammenführen…** wählen. Nur committete Arbeit wird zusammengeführt.

## Ordnen

- **Umbenennen, taggen, archivieren, löschen:** im Menü ⋯ der Sitzung oder per Rechtsklick auf sie in der Seitenleiste.
- **Suchen:** Die Filter-Schaltfläche neben **Sitzung suchen** gruppiert und filtert nach Status, Tag, archiviert, Agent und danach, wann eine Sitzung zuletzt verwendet wurde: heute, in den letzten 7 Tagen oder in den letzten 30 Tagen. **Filter speichern…** behält einen Filter.

> Löschen entfernt das Transkript von der Festplatte. Das lässt sich nicht rückgängig machen.

## Mehrere gleichzeitig

| Ansicht | Wofür |
| --- | --- |
| Bereiche | Die Schaltflächen unten in der Seitenleiste zeigen eine bis vier Sitzungen. Drei stehen als eine neben zwei übereinander oder nebeneinander in Spalten. Eine Sitzung hineinziehen oder mit ⌘-Klick anklicken. |
| Board | Eine Karte je Issue aus dem Backlog eines Arbeitsablaufs, eine Zeile je Projekt: Backlog, In Arbeit, In Prüfung, Erledigt. |
| Braucht Aufmerksamkeit (⌘0) | Alles, was auf eine Antwort wartet, über alle Projekte hinweg. J und K wechseln zwischen den Anfragen. |

![Braucht Aufmerksamkeit, mit einer wartenden Anfrage](attention)

## Der rechte Seitenbereich

**Seitenbereich** im Kopf der Sitzung blendet ihn ein.

| Tab | Zeigt |
| --- | --- |
| Freigaben | Was auf eine Antwort wartet, was entschieden wurde und die Regeln nach ihrer Herkunft |
| Diff | Änderungen seit dem Start der Sitzung; stagen, committen, zusammenführen |
| Dateien | Das Projekt, mit den Änderungen des Agenten markiert; Dateien lesen und Markdown bearbeiten |
| Terminal | Eine Shell in der Umgebung der Sitzung |
| Vorschau | Die laufende App, nach Port |
| Einstellungen (das Zahnrad) | Worauf die Sitzung läuft, ihre Berechtigungen, Ordner und Werkzeuge, Token, Kosten und was das Modell sieht |

Wo die Namen der Tabs nicht nebeneinander passen, zeigt ein Tab nur sein Symbol, und der Tooltip nennt den Namen. In einem schmalen Seitenbereich zeigt **Dateien** den Baum oder die gewählte Datei; der Pfeil vor dem Dateinamen führt zurück zum Baum.

Eine Markdown-Datei öffnet sich formatiert. **Bearbeiten** zeigt ihren Text zum Ändern, und **Speichern** oder ⌘S schreibt ihn; bis dahin bleibt die Datei, wie sie war, und das Getippte bleibt erhalten, wenn etwas anderes geöffnet wird. Ändert der Agent die Datei in der Zwischenzeit, fragt FreeLoop, welche Fassung bleiben soll. Andere Dateien öffnet **Im Editor öffnen**.

> Das Terminal läuft mit den Rechten des eigenen Benutzerkontos, ohne Freigaben, und der Agent sieht nicht, was dort getippt wird.

Das Terminal öffnet sich, ohne den Agenten zu starten. Für einen Agenten, der sich mit einem eigenen Befehl anmeldet, etwa Copilot CLI, gibt es dort **Anmelden bei …**: Das führt diesen Befehl in einer neuen Shell aus, auf dem Node.js, auf dem der Agent läuft; der Agent behält seine Anmeldung, und FreeLoop sieht sie nie.
