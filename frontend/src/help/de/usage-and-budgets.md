# Nutzung, Preise und Kostenrahmen

Sehen, was die Sitzungen verbrauchen und kosten, und Kostenrahmen festlegen, die warnen.

## Die Nutzungsansichten öffnen

Die Schaltfläche **Nutzung** in der Seitenleiste öffnet die Nutzungsseite. Auf einen Bereich gezogen, lässt sich die Nutzung neben den Sitzungen verfolgen. In einem Bereich blättern Pfeile durch Letzte Stunden, Letzte 12 Monate, Token, Nach Modell und Effizienz.

Sobald etwas, das heute verbraucht wurde, einen Preis hat oder ein Kostenrahmen fast erreicht ist, zeigt die Seitenleiste auch die geschätzten Kosten von heute.

## Die Diagramme lesen

| Reiter | Zeigt |
| --- | --- |
| Übersicht | Die wichtigsten Zahlen des Zeitraums, Ihre Budgets, die Limits der Agenten und die letzten 12 oder 24 Stunden, mit jedem Modellaufruf, sobald er fertig ist. |
| Token und Kosten | 7 Tage bis 12 Monate, verglichen mit dem Zeitraum davor. |
| Aktivität, Freigaben, Effizienz | Die letzten 12 Monate als Kalender und was Agenten getan haben, wer über jede Freigabe entschieden hat, was eine Runde und ein Commit brauchen. |

![Die Nutzungsseite](usage)

Eine lange Tabelle zeigt zuerst ihre ersten Zeilen, **Alle anzeigen** zeigt den Rest. In einem schmalen Fenster lässt eine Tabelle ihre Nebenspalten weg, sodass nichts seitwärts scrollt; der CSV-Export enthält jede Spalte.

Unter **Token und Kosten** teilt **Gruppieren nach** das Diagramm nach Token-Art, Modell, Anbieter oder Agent oder Projekt auf. Filter gelten für jeden Reiter, und **Filter zurücksetzen** entfernt sie. **CSV exportieren…** speichert die Daten.

## Was geschätzt bedeutet

Freeloop zählt die Token jedes Modellaufrufs, auch die externer Agenten, die sie melden. Kosten sind eine Schätzung: Token mal ein Preis in US-Dollar pro Million Token.

Die Preise kommen aus **Einstellungen → Kosten**. Modelle von Anthropic, OpenAI und Google nutzen die offiziellen Listenpreise ihrer API. Eine unter Preise hinzugefügte Zeile hat Vorrang, sodass sich ein eigener Preis eintragen lässt oder einer für ein Modell, das nicht gelistet ist. Ein Modell kann ein Muster wie `claude-*` sein, und die erste passende Zeile gilt.

Die Liste kommt mit der App, daher hat ein Modell, das neuer ist als die installierte Version, womöglich noch keinen Preis. **Preise aktualisieren** lädt die heutigen Listenpreise aus einer öffentlichen Liste auf GitHub und sagt, was sich geändert hat. Auch die frühere Nutzung eines neuen Modells bekommt einen Preis. Ein geänderter Preis gilt ab diesem Tag, und frühere Nutzung behält ihren.

- Ein Modell ohne Preis zählt als kostenlos. Die Seite sagt, wie viele Token das sind, und bietet **Preise hinzufügen** an.
- Manche Agenten melden für eine Runde keine Token oder nur eine Summe. Ein Hinweis sagt, welche, und die Kosten lassen diese Runden weg.
- Ein Agent, der Token meldet, aber nicht sein Modell, etwa Gemini CLI, lässt sich trotzdem bepreisen. Dazu in seinem Profil auf der Seite Profile **Modell, auf dem der Agent läuft** setzen.
- Ein Agent schreibt den Namen eines Modells manchmal anders als die Preisliste. Punkt und Bindestrich gelten als gleich: `claude-opus-5.5` von Copilot CLI wird als `claude-opus-5-5` bepreist.
- Eine Zahl, die etwas auslässt, endet auf **+**.

> Ist im Zeitraum nichts bepreist, bleibt die Auswahl Kosten gesperrt, bis ein Preis hinzugefügt ist.

## Limits der Agenten

Der Abschnitt Nutzungslimits im Reiter **Übersicht** zeigt, wie viel eines Kontolimits ein Agent als verbraucht gemeldet hat, wann es zurückgesetzt wird und wie alt die Meldung ist. Ein Limit kann **Nahe am Limit** oder **Limit erreicht** lauten. Hat ein Agent einige Male gemeldet, sagt die Kachel auch, wann das Limit beim Tempo der letzten Zeit erreicht wäre, oder wie voll es beim Zurücksetzen etwa sein wird. Verbrauch außerhalb von Freeloop ist in diesem Tempo nicht enthalten.

Freeloop fragt keinen Hersteller nach diesen Zahlen. Sie kommen mit den eigenen Modellaufrufen eines Agenten, sodass ein Limit erst nach dem nächsten Aufruf des Agenten erscheint. API-Keys und lokale Modelle melden keine.

## Was ein Abonnement wert ist

Wer einen Agenten monatlich bezahlt, etwa Max für Claude Code, gibt das unter **Einstellungen → Kosten → Abonnements** an: auf **Abonnement hinzufügen** klicken, dann den Agenten wählen und den Tarif und seinen Preis pro Monat in US-Dollar eintragen.

Der Abschnitt Abonnements im Reiter **Effizienz** zeigt dann für jeden der letzten sechs Monate, was die Arbeit des Agenten zu API-Preisen gekostet hätte, das Wievielfache des Tarifpreises das ist und das höchste Wochenlimit, das der Agent gemeldet hat. Der laufende Monat zeigt den Betrag bisher und wo er bei diesem Tempo endet.

- Freeloop liest die Anmeldung eines Agenten nie und kann ein Abonnement daher nicht von einem API-Key unterscheiden. Die ganze Arbeit des Agenten zählt, auch die mit einem Key.
- Arbeit ohne Preis und Durchgänge, für die der Agent keine Tokens gemeldet hat, bleiben außen vor, und ein Hinweis sagt das.

## Was ein Commit kostet

Der Tab **Effizienz** der Nutzungsseite zeigt Woche für Woche, was jeder Commit einer Sitzung gekostet hat: den Verbrauch der Sitzung seit ihrem vorigen Commit, ihre Subagenten eingeschlossen. Kostet dieselbe Art Arbeit mehr oder bringt ein Prozent des Limits eines Agenten weniger, hat sich ein Modell oder ein Abo geändert.

- Median und mittlere Hälfte halten einem einzelnen riesigen Commit stand. **Alle Ausgaben pro Commit** und **Ohne folgenden Commit** zählen auch die Arbeit, die zu keinem Commit führte.
- **Pro 1 % von** einem Limit ist, was ein Prozent davon brachte, zu heutigen Preisen. Verbrauch anderswo, etwa durch den Agenten in einem Terminal, geht unbemerkt vom selben Limit ab und lässt ein Prozent billiger aussehen.
- Eine Änderung wird genannt, sobald die letzten 2 Wochen und die 8 davor je genug Commits haben. Bis dahin sagt der Tab, dass es zu früh ist.
- Ein Klick auf eine Woche zeigt ihre mittlere Hälfte, alle Ausgaben pro Commit, Zeilen pro Commit, was 1 % jedes Limits brachte, und ihre Commits.

Commits aus einem Terminal, außerhalb jeder Sitzung, sind nicht enthalten. **Commits als CSV exportieren…** speichert die Liste.

## Kostenrahmen festlegen

Ein Kostenrahmen ist ein Betrag geschätzter Ausgaben. Unter **Einstellungen → Kosten → Kostenrahmen** auf **Kostenrahmen hinzufügen** klicken und festlegen:

![Preise, Kostenrahmen und die Kosten der letzten 30 Tage](budgets)

| Feld | Bedeutung |
| --- | --- |
| Zeitraum | Pro Tag oder Pro Monat, in der Ortszeit. |
| Betrag in US-Dollar | Das Limit. |
| Für | Jede Sitzung oder ein Profil. |

Ein Kostenrahmen zählt nur bepreiste Nutzung, und seine Zeile sagt, was er auslässt. Jeder Kostenrahmen zeigt eine Anzeige auf dem Reiter Token und Kosten.

- Ab 80 % markieren die Nutzungsseite und die Seitenleiste den Kostenrahmen als fast erreicht, und bei eingeschalteten Benachrichtigungen kommt einmal pro Zeitraum eine Benachrichtigung.
- Ist der Betrag erreicht, geschieht dasselbe noch einmal, und die Warteschlange startet unter diesem Kostenrahmen keine neue Aufgabe.
- Die Warteschlange wartet auch, wenn das Limit eines Agenten nahe oder erreicht ist.

> Laufende Sitzungen werden nie angehalten. Ein Kostenrahmen warnt und hält die Warteschlange an, mehr nicht.
