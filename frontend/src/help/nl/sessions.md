# Sessies en panelen

In een sessie werken, er veel op orde houden en meerdere naast elkaar zien.

## Een sessie starten

**Nieuwe sessie** kiezen in de zijbalk, of op ⌘K drukken en het daar kiezen. In het berichtvak:

![Een sessie, met links de sessies en rechts het geopende paneel](session)

- Enter verstuurt, Shift+Enter voegt een regel toe.
- `@` voegt een bestand uit het project bij.
- `/` toont opdrachten: de modi en wat de agent aanbiedt.
- Bestanden naar de sessie slepen, of **Bestanden toevoegen** gebruiken, om ze bij te voegen: afbeeldingen gaan als afbeeldingen naar het model, korte tekst gaat in het bericht, en al het grotere of wat geen tekst is, tot 500 MB, wordt gekopieerd naar de map `.freeloop-attachments` van het project, die git overslaat, en de agent leest het daar. Geplakte bestanden gaan in het bericht en moeten dus afbeeldingen of korte tekst zijn.

Terwijl een beurt loopt, wacht een nieuw bericht in een wachtrij tot de beurt eindigt. **Stoppen** beëindigt de beurt.

## Goedkeuringen beantwoorden

Wil de agent iets doen waarover het beleid niet beslist, dan verschijnt een kaart met de opdracht of de bestanden. **Eén keer toestaan**, **Altijd toestaan** of **Weigeren** kiezen, eventueel met een notitie voor de agent.

![Een goedkeuringskaart in het gesprek](approval)

> **Altijd toestaan** bewaart een regel. Het menu ernaast bepaalt of die voor deze sessie of overal geldt.

## Teruggaan of aftakken

Met de muis naar een van de eigen berichten wijzen:

- **Tot hier terugspoelen** zet de bestanden en het gesprek terug naar vóór dat bericht, en het bericht weer in het vak. Eerst komt er een vraag. Teruggezet wordt de hele map: zolang in een andere sessie in dezelfde map een beurt loopt, kan dat niet, en een sessie daar die sindsdien bestanden heeft gewijzigd, krijgt een melding in haar gesprek.
- **Hier aftakken** start een nieuwe sessie met het gesprek tot aan dat bericht.

Is de context voor 80% vol, dan vat **Context comprimeren** in de kop het gesprek samen, zodat elk bericht minder verstuurt.

## Sessies gescheiden houden met worktrees

**In een eigen Git-worktree en branch werken**, in het formulier voor een nieuwe sessie, geeft de sessie een eigen checkout, zodat sessies in één project niet dezelfde bestanden bewerken. Daarvoor moet het project vertrouwd zijn.

Om het werk terug te halen: het committen en daarna **Samenvoegen…** kiezen op het tabblad Diff. Alleen gecommit werk wordt samengevoegd.

## Ordenen

- **Naam wijzigen, taggen, archiveren, verwijderen:** in het ⋯-menu van de sessie, of met een rechtsklik op de sessie in de zijbalk.
- **Zoeken:** de filterknop naast **Sessie zoeken** groepeert en filtert op status, tag, gearchiveerd, agent en wanneer een sessie voor het laatst is gebruikt: vandaag, in de afgelopen 7 dagen of in de afgelopen 30 dagen. **Filter bewaren…** bewaart een filter.

> Verwijderen haalt het transcript van de schijf. Dat kan niet ongedaan worden gemaakt.

## Meerdere tegelijk

| Weergave | Waarvoor |
| --- | --- |
| Panelen | De knoppen onderaan de zijbalk tonen één tot vier sessies. Een sessie erin slepen, of er met ⌘-klik op klikken. |
| Bord | Eén kaart per issue uit de backlog van een werkstroom, een rij per project: Backlog, In behandeling, In beoordeling, Klaar. |
| Vraagt aandacht (⌘0) | Alles wat op een antwoord wacht, over alle projecten heen. J en K gaan van verzoek naar verzoek. |

![Vraagt aandacht, met een wachtend verzoek](attention)

## Het rechterpaneel

**Paneel** in de kop van de sessie toont het.

| Tabblad | Toont |
| --- | --- |
| Goedkeuringen | Wat op een antwoord wacht, wat er is besloten en de regels naar herkomst |
| Diff | Wijzigingen sinds de start van de sessie; stagen, committen, samenvoegen |
| Bestanden | Het project, met de wijzigingen van de agent gemarkeerd; bestanden lezen en Markdown bewerken |
| Terminal | Een shell in de omgeving van de sessie |
| Voorbeeld | De draaiende app, per poort |
| Instellingen (het tandwiel) | Waarop de sessie draait, haar rechten, mappen en hulpmiddelen, tokens, kosten en wat het model ziet |

Waar de namen van de tabbladen niet naast elkaar passen, toont een tabblad alleen zijn pictogram, en de tooltip noemt de naam. In een smal paneel toont **Bestanden** de boom of het gekozen bestand; de pijl voor de bestandsnaam gaat terug naar de boom.

Een Markdown-bestand opent opgemaakt. **Bewerken** toont de tekst om te wijzigen, en **Opslaan** of ⌘S schrijft die weg; tot dan blijft het bestand zoals het was, en wat is getypt blijft bewaard als er iets anders wordt geopend. Wijzigt de agent het bestand intussen, dan vraagt Freeloop welke versie moet blijven. Andere bestanden opent **Openen in editor**.

> De terminal draait met de rechten van het eigen gebruikersaccount, zonder goedkeuringen, en de agent ziet niet wat daar wordt getypt.

De terminal opent zonder de agent te starten. Voor een agent die zich met een eigen opdracht aanmeldt, zoals Copilot CLI, staat daar **Aanmelden bij …**: dat voert die opdracht uit in een nieuwe shell, op de Node.js waarop de agent draait; de agent bewaart de aanmelding, en Freeloop ziet die nooit.
