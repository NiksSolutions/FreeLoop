# Darstellung und Stile

**Einstellungen → Darstellung** legt fest, wie das Fenster aussieht: Farbmodus, Textgröße und Sprache, die Schriften, die Farben und Stile, die Schriften und Farben unter einem Namen festhalten.

## Schriften und Farben

Eine Schrift gilt für Text: die Oberfläche und die Nachrichten. Die andere gilt für Code: Codeblöcke, Ausgaben von Werkzeugen, Diffs und das Terminal. Eine Schrift, die auf diesem Computer fehlt, wird durch die eigene Schrift der App ersetzt.

![Einstellungen → Darstellung](appearance)

Neben jeder Schrift steht ihre **Stärke**, von Leicht bis Halbfett; Normal ist die der App. Überschriften und fetter Text gehen mit der Stärke des Texts mit und bleiben fetter als sie, fetter Text im Terminal ebenso mit der des Codes. Eine Schrift ohne die gewählte Stärke zeigt die nächste, die sie hat. In `config.yaml` sind die Stärken `ui.textWeight` und `ui.codeWeight`, jeweils 100 bis 900 in Schritten von 100.

Ein Stil legt alle Farben auf einmal fest; **Jede Farbe einzeln einstellen** unter **Farben** öffnet die Liste. Farben werden für die helle und die dunkle Darstellung getrennt festgelegt, und eine Änderung ist sofort zu sehen. FreeLoop warnt, wenn Text schwer lesbar wird. Die Farben stehen in `colors.json` im Datenordner, die sich auch von Hand bearbeiten lässt.

## Glas

**Glas** zeigt Seitenleiste, Bereiche, Tableisten, Menüs und das Nachrichtenfeld als durchscheinendes, weichgezeichnetes Glas über einem sanften Hintergrund in den Farben des Stils; das Gespräch und die anderen Lesebereiche bleiben fast deckend. Auf dem Mac reicht der Inhalt dann unter die Fensterknöpfe, und das Fenster lässt sich am Streifen an seinem oberen Rand ziehen. **Fensterdeckkraft** macht das ganze Fenster durchscheinend, Text eingeschlossen, von 100 % bis 80 %. Beides wirkt sofort, ohne Neustart. Verlangt das System weniger Transparenz oder mehr Kontrast, wird Glas deckend gezeichnet. In `config.yaml` heißen sie `ui.glass` und `ui.windowOpacity`.

## Anbieterkennzeichen

Worauf eine Sitzung läuft, steht in der Seitenleiste in Worten, und in ihrem Bereich zeigt es ein kleines Kennzeichen: zwei Buchstaben in einem Rahmen, in der Farbe dessen, worauf sie läuft. Der Balken vor einer Sitzung in der Seitenleiste hat die Farbe ihres Projekts, nicht die des Kennzeichens. Unter **Anbieterkennzeichen** lassen sich die Farbe ändern, Buchstaben eingeben oder mit **Bild…** ein eigenes Bild wählen. FreeLoop zeigt kein Logo eines Herstellers und holt keines; ein gewähltes Bild wird zu einem kleinen PNG verkleinert und in `config.yaml` gespeichert, nur auf diesem Computer.

## Stile

Ein Stil hält die beiden Schriften und die Farben beider Darstellungen unter einem Namen fest, sodass ein Wechsel zwischen zwei Erscheinungsbildern ein Schritt ist. Farbmodus, Textgröße, die Stärken der Schriften und Sprache gehören nicht zu einem Stil.

FreeLoop bringt sieben Stile mit, aufgeführt unter **Mitgeliefert**: Niks Theme, Solarized, Nord, Gruvbox, Rosé Pine, Dracula und Obsidian Default. Jeder färbt auch die Nutzungsdiagramme in seinen eigenen Farbtönen. Ein mitgelieferter Stil wird gewählt und als neuer gespeichert wie jeder andere, aber nie aktualisiert oder gelöscht: Für eine eigene Fassung ihn wählen, nach Belieben ändern und als neuen Stil speichern. Ändert eine neue Version von FreeLoop einen gewählten mitgelieferten Stil, folgt das Erscheinungsbild ihr, außer seither wurde eine Schrift oder Farbe geändert; dann bleibt es, wie es ist, als geändert markiert, und **Verwerfen** übernimmt die neue Version.

- **Als neuen speichern…** speichert die Schriften und Farben auf dem Bildschirm als Stil.
- Einen Stil unter **Stil** wählen oder „Stil“ in die Befehlspalette tippen, um zu ihm zu wechseln.
- Nach der Änderung einer Schrift oder Farbe gilt der Stil als geändert. **Stil aktualisieren** behält die Änderung im Stil; **Verwerfen** kehrt zu dem zurück, was der Stil enthält.
- Ein Wechsel weg von Schriften und Farben, die kein Stil enthält, fragt zuerst nach, da sie sonst verloren wären.

## Einen Stil weitergeben

Jeder Stil ist eine Datei im Ordner `styles` im Datenordner, den die Schaltfläche {{Im Finder zeigen|Im Explorer zeigen|Im Dateimanager zeigen}} öffnet. Zum Weitergeben eines Stils seine Datei verschicken. Zum Hinzufügen die Datei in diesen Ordner legen: Nach einer Sekunde steht der Stil in der Liste.

```
{
  "version": 1,
  "name": "Paper",
  "textFont": "Inter",
  "codeFont": "",
  "light": { "accent": "#7c3aed", "bg": "#fdfcf8" },
  "dark": {}
}
```

Der Name der Datei, aus Kleinbuchstaben, Ziffern und Bindestrichen, ist die ID des Stils. Ein Stil enthält nur Namen von Schriften und Farben als Hex-Wert oder `rgb()`, daher kann ein Stil von jemand anderem nichts aus dem Internet laden und nichts außer dem Aussehen ändern. Ein Wert, der keins von beidem ist, wird in den Einstellungen gemeldet und weggelassen.
