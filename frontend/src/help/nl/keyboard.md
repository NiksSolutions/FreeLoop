# Toetsenbord en opdrachtenpalet

Alles vinden met het palet, en de toetscombinaties bekijken of wijzigen.

## Het opdrachtenpalet gebruiken

⌘K opent het palet; nog een keer drukken of Escape sluit het weer. Het bereikt bijna alles wat aan te klikken is: pagina's, sessies, acties en de bediening van de open sessie.

![Het opdrachtenpalet](palette)

- Met ↑ en ↓ bewegen en met Enter het gemarkeerde item uitvoeren.
- Er is pas iets gemarkeerd na typen of bewegen, zodat ⌘K gevolgd door een reflexmatige Enter niets uitvoert.
- Een hint rechts toont de toetscombinatie die hetzelfde doet.

Vóór het typen toont het vier onderdelen:

| Onderdeel | Toont |
| --- | --- |
| Wacht op antwoord | Goedkeuringen die een antwoord nodig hebben |
| Acties | Bijvoorbeeld Nieuwe sessie en Demo proberen |
| Recente sessies | De vijf nieuwste |
| Navigeren naar | Pagina's zoals Bord, Wachtrij, Aanbieders, Profielen, Beleid en Instellingen |

Typen zoekt. Het onderdeel Deze sessie bevat wat de open sessie aanbiedt, zoals Beurt stoppen, Goedkeuringen tonen en Verdergaan met een ander profiel. Het onderdeel Help vindt de pagina's van deze help.

Met `/` vooraan wordt alleen in de opdrachten van de open sessie gezocht: modi, de opdrachten die de agent ervan aanbiedt, de slash-opdrachten van het profiel en de prompts van de MCP-servers.

## Standaardtoetscombinaties

{{|Op Windows en Linux neemt Ctrl de plaats in van de Command-toets van de Mac, en Alt die van Option.}}

| Actie | Toetsen |
| --- | --- |
| Opdrachtenpalet openen | ⌘K |
| Instellingen openen | ⌘, |
| ‘Vraagt aandacht’ openen | ⌘0 |
| Grotere tekst | ⌘+ (⌘= werkt ook) |
| Kleinere tekst | ⌘- |
| Dicteren in het berichtvak | ⌘⇧D |
| Naar het paneel links, rechts, erboven, eronder | {{⌃⇧← ⌃⇧→ ⌃⇧↑ ⌃⇧↓|Alt+Shift+← Alt+Shift+→ Alt+Shift+↑ Alt+Shift+↓}} |
| Goedkeuring: eenmaal toestaan | Y |
| Goedkeuring: altijd toestaan | A |
| Goedkeuring: weigeren | N |

Sommige toetscombinaties liggen vast:

- ⌘1 tot ⌘9 openen de sessies die bovenaan in de zijbalk staan.
- {{⌥⌘1 tot ⌥⌘4|Alt+1 tot Alt+4}} maken een paneel actief, en {{⌥⌘← en ⌥⌘→|Alt+← en Alt+→}} gaan van paneel naar paneel.
- In de terminal van een sessie {{dienen ⌘C en ⌘V om te kopiëren en te plakken, en gaat ⌃C naar de shell.|dienen Ctrl+Shift+C en Ctrl+Shift+V om te kopiëren en te plakken, net als Ctrl+V en, met geselecteerde tekst, Ctrl+C. Anders gaat Ctrl+C naar de shell.|dienen Ctrl+Shift+C en Ctrl+Shift+V om te kopiëren en te plakken, en gaat Ctrl+C naar de shell.}}

## Een toetscombinatie wijzigen

**Instellingen → Toetsenbord** openen, de toets naast een actie kiezen en de nieuwe combinatie indrukken. Escape laat hem zoals hij was, **Herstellen** zet de standaard terug.

![De sneltoetsen onder Instellingen → Toetsenbord](keyboard)

Freeloop weigert een toets die niet kan werken, en zegt waarom:

- Een app-toetscombinatie heeft {{⌘ of ⌃|Ctrl}} nodig, of {{⌥|Alt}} met een pijl of een andere benoemde toets, zodat hij ook tijdens het typen werkt.
- Toetsen die {{macOS|Windows|Linux}} en de app voor zichzelf houden, zoals ⌘C, ⌘V, {{⌘Q|⌘Y}} en ⌘1 tot ⌘9, zijn niet te gebruiken.
- Een toets die al voor een andere actie wordt gebruikt, wordt geweigerd.
- Een goedkeuringstoets is één letter zonder modificatietoets.

## Goedkeuringen met toetsen beantwoorden

De letters Y, A en N werken alleen als geen tekstveld de focus heeft. Deze werken overal, ook in het berichtvak:

| Antwoord | Toetsen |
| --- | --- |
| Eenmaal toestaan | ⌘↩ |
| Altijd toestaan | ⌘⇧↩ |
| Weigeren | ⌘⇧⌫ |

In Vraagt aandacht kiezen J en K of de pijltoetsen welk verzoek de toetsen beantwoorden.

In een sessie beantwoorden de toetsen een verzoek alleen zolang de kaart ervan in beeld is. Is die weggescrold of is de toolkaart ingeklapt, dan doen ze niets, en verschijnt aan de rand van het gesprek **Toestemming nodig ↓**. Een klik daarop scrolt naar het verzoek. Er wordt niets mee beslist.

> Een kaart negeert deze toetsen even nadat hij de kaart is geworden die de toetsen beantwoorden, als hij verschijnt, in beeld komt of de vorige is beantwoord, zodat een toets die voor iets anders werd ingedrukt geen aanroep kan goedkeuren die nog niet is gelezen. Een ingehouden toets antwoordt één keer, geen toets antwoordt zolang een dialoog zoals het opdrachtenpalet open is, en een plan wordt alleen met de eigen knoppen beantwoord, in de eigen sessie.

## Eerdere prompts en aanvullen in het berichtvak

Het berichtvak vult aan met wat eerder is getypt. Daarvoor gaat niets naar een model.

| Toetsen | Doet |
| --- | --- |
| Tab, → of End | De grijze rest overnemen van een eerdere prompt die net zo begint als de tekst |
| {{⌥→|Ctrl+→}} | Het volgende woord ervan overnemen |
| Escape | De grijze tekst verbergen tot er verder wordt getypt |
| ↑ in een leeg vak | De eerdere prompts van dit project terughalen, de nieuwste eerst |
| ↑ na één regel tekst | Alleen de prompts terughalen die ermee beginnen |
| ↓ | Weer vooruit; na de nieuwste komt terug wat in het vak stond |

- De grijze tekst verschijnt alleen bij één regel met de cursor aan het eind, en alleen uit de prompts van dit project.
- In een prompt van meerdere regels gaan ↑ en ↓ eerst tussen de regels.
- **Eerdere prompts doorzoeken** in het palet toont de prompts met elk woord uit het vak, die van dit project eerst. Enter zet er een in het vak zonder hem te verzenden.
- Na `@` staan de bestanden die de sessie heeft gelezen, bewerkt of genoemd bovenaan, daarna die welke git als gewijzigd meldt.
- Na de naam van een opdracht en een spatie toont het vak wat de opdracht verwacht, als de agent dat aangeeft.
