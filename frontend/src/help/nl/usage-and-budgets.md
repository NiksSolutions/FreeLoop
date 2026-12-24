# Gebruik, prijzen en budgetten

Zien wat de sessies verbruiken en kosten, en budgetten instellen die waarschuwen.

## De gebruiksweergaven openen

De knop **Gebruik** in de zijbalk opent de gebruikspagina. Naar een paneel gesleept, blijft het gebruik naast de sessies in beeld. In een paneel bladeren pijlen door Afgelopen uren, Afgelopen 12 maanden, Tokens, Per model en Efficiëntie.

Zodra iets dat vandaag is verbruikt een prijs heeft, of een budget bijna is bereikt, toont de zijbalk ook de geschatte kosten van vandaag.

## De grafieken lezen

| Tabblad | Toont |
| --- | --- |
| Overzicht | De belangrijkste cijfers van de periode, je budgetten, de limieten van agents en de laatste 12 of 24 uur, met elke modelaanroep zodra die klaar is. |
| Tokens en kosten | 7 dagen tot 12 maanden, vergeleken met de periode ervoor. |
| Activiteit, Goedkeuringen, Efficiëntie | De afgelopen 12 maanden als kalender en wat agents deden, wie over elke goedkeuring besliste, wat een beurt en een commit kosten. |

![De gebruikspagina](usage)

Een lange tabel toont eerst haar eerste rijen, **Alle tonen** toont de rest. In een smal venster laat een tabel haar bijkolommen weg, zodat niets zijwaarts schuift; de CSV-export bevat elke kolom.

Op **Tokens en kosten** splitst **Groeperen op** de grafiek naar soort token, model, aanbieder of agent, of project. Filters gelden voor elk tabblad, en **Filters wissen** verwijdert ze. **CSV exporteren…** slaat de gegevens op.

## Wat geschat betekent

Freeloop telt de tokens van elke modelaanroep, ook die van externe agents die ze melden. Kosten zijn een schatting: tokens maal een prijs in Amerikaanse dollars per miljoen tokens.

Prijzen komen uit **Instellingen → Kosten**. Modellen van Anthropic, OpenAI en Google gebruiken de officiële catalogusprijzen van hun API. Een regel die onder Prijzen wordt toegevoegd gaat voor, zodat een eigen prijs kan worden ingevoerd, of een prijs voor een model dat niet in de lijst staat. Een model kan een patroon zijn zoals `claude-*`, en de eerste passende regel geldt.

De lijst komt met de app, dus een model dat nieuwer is dan de geïnstalleerde versie heeft misschien nog geen prijs. **Prijzen bijwerken** haalt de catalogusprijzen van vandaag op uit een openbare lijst op GitHub en vermeldt wat er is gewijzigd. Ook eerder gebruik van een nieuw model krijgt een prijs. Een gewijzigde prijs geldt vanaf die dag, en eerder gebruik houdt zijn prijs.

- Een model zonder prijs telt als gratis. De pagina vermeldt hoeveel tokens dat zijn en biedt **Prijzen toevoegen** aan.
- Sommige agents melden voor een beurt geen tokens, of alleen een totaal. Een opmerking vermeldt welke, en de kosten laten die beurten weg.
- Een agent die wel tokens meldt maar niet zijn model, zoals Gemini CLI, kan toch een prijs krijgen. Daarvoor **Model waarop de agent draait** instellen in zijn profiel op de pagina Profielen.
- Een agent schrijft de naam van een model soms anders dan de prijslijst. Een punt en een streepje gelden als gelijk: `claude-opus-5.5` van Copilot CLI krijgt de prijs van `claude-opus-5-5`.
- Een bedrag waarin iets ontbreekt, eindigt op **+**.

> Als er in de periode niets een prijs heeft, blijft de keuze Kosten uitgeschakeld tot er een prijs is toegevoegd.

## Limieten van agents

Het onderdeel Limieten van het tabblad **Overzicht** toont hoeveel van een accountlimiet een agent als verbruikt heeft gemeld, wanneer die opnieuw begint en hoe oud de melding is. Een limiet kan **Dicht bij de limiet** of **Limiet bereikt** aangeven. Heeft een agent een paar keer gemeld, dan zegt de tegel ook wanneer de limiet in het recente tempo bereikt zou zijn, of hoe vol die ongeveer is bij de reset. Verbruik buiten Freeloop zit niet in dat tempo.

Freeloop vraagt geen enkele leverancier om deze cijfers. Ze komen mee met de eigen modelaanroepen van een agent, dus een limiet verschijnt pas na de volgende aanroep van de agent. API-keys en lokale modellen melden er geen.

## Wat een abonnement waard is

Wie een agent per maand betaalt, zoals Max voor Claude Code, geeft dat op onder **Instellingen → Kosten → Abonnementen**: op **Abonnement toevoegen** klikken, dan de agent kiezen en het abonnement en de prijs per maand in Amerikaanse dollars invullen.

Het onderdeel Abonnementen van het tabblad **Efficiëntie** toont dan voor elk van de afgelopen zes maanden wat het werk van de agent tegen API-prijzen had gekost, hoeveel keer de prijs van het abonnement dat is en de hoogste weeklimiet die de agent meldde. De lopende maand toont het bedrag tot nu toe en waar die in dit tempo uitkomt.

- Freeloop leest de aanmelding van een agent nooit en kan een abonnement dus niet van een API-key onderscheiden. Al het werk van de agent telt, ook dat met een key.
- Werk zonder prijs en beurten waarvoor de agent geen tokens meldde, blijven buiten beschouwing, en een opmerking zegt dat.

## Wat een commit kost

Het tabblad **Efficiëntie** van de gebruikspagina toont week na week wat elke commit van een sessie kostte: het verbruik van de sessie sinds haar vorige commit, haar subagents inbegrepen. Gaat hetzelfde soort werk meer kosten, of levert een procent van de limiet van een agent minder op, dan is een model of een abonnement veranderd.

- De mediaan en de middelste helft zijn bestand tegen een enkele enorme commit. **Alle uitgaven per commit** en **Zonder volgende commit** tellen ook het werk mee dat tot geen commit leidde.
- **Per 1% van** een limiet is wat een procent ervan opleverde, tegen de prijzen van vandaag. Verbruik elders, zoals de agent in een terminal, gaat ongezien van dezelfde limiet af en laat een procent goedkoper lijken.
- Een verandering wordt genoemd zodra de laatste 2 weken en de 8 daarvoor elk genoeg commits hebben. Tot dan zegt het tabblad dat het te vroeg is.
- Klik op een week voor haar middelste helft, alle uitgaven per commit, regels per commit, wat 1% van elke limiet opleverde, en haar commits.

Commits vanuit een terminal, buiten elke sessie, zijn weggelaten. **Commits exporteren als CSV…** bewaart de lijst.

## Budgetten instellen

Een budget is een bedrag aan geschatte uitgaven. Onder **Instellingen → Kosten → Budgetten** op **Budget toevoegen** klikken en instellen:

![Prijzen, budgetten en de kosten van de afgelopen 30 dagen](budgets)

| Veld | Betekenis |
| --- | --- |
| Periode | Per dag of Per maand, in de lokale tijd. |
| Bedrag in Amerikaanse dollars | De limiet. |
| Voor | Elke sessie, of één profiel. |

Een budget telt alleen gebruik met een prijs, en de regel ervan vermeldt wat het weglaat. Elk budget toont een meter op het tabblad Tokens en kosten.

- Vanaf 80% markeren de gebruikspagina en de zijbalk het budget als bijna bereikt, en als meldingen aan staan komt er één melding per periode.
- Zodra het bedrag is bereikt, gebeurt hetzelfde nog eens en start de wachtrij onder dat budget geen nieuwe taak meer.
- De wachtrij wacht ook als de limiet van een agent dichtbij of bereikt is.

> Lopende sessies worden nooit gestopt. Een budget waarschuwt en houdt de wachtrij tegen, meer niet.
