# Werkstromen

In fasen werken: het ontwerp vastleggen, opschrijven, in plakjes snijden en de onbewaakte delen aan agents overlaten.

## Wat een werkstroom is

Een werkstroom geeft een sessie slash-opdrachten, één per fase. De ingebouwde, **Plan, slice, run AFK**, volgt de manier van werken met agents van Matt Pocock:

| Opdracht | Wat er gebeurt |
| --- | --- |
| `/grill <brief>` | De agent stelt vragen over de briefing, één tegelijk, elk met het antwoord dat hij voorstelt. In de modus Plannen, dus er wordt niets geschreven. |
| `/prd` | Hij schrijft het vastgelegde ontwerp als PRD in `backlog/prds/`. |
| `/slice` | Hij splitst de PRD op in issues in `backlog/issues/`: dunne plakjes door elke laag, elk gemarkeerd als AFK of mens, met wat ze blokkeert. Daarna commit hij ze. |
| `/afk` | Opent het dialoogvenster van de AFK-run. |
| `/review` | Een tweede agent beoordeelt de wijzigingen van deze sessie, alleen lezend. |
| `/cleanup` | Haalt afgeronde issues en PRD's uit het project. |

Elke tool-aanroep gaat nog steeds door het beleid, in elke fase.

## Er een starten

1. **Instellingen → Werkstromen** openen en op **Vaardigheden installeren** klikken. De vaardigheden van de fasen gaan naar de eigen vaardighedenopslag van Freeloop, met de herkomst vastgelegd. Er wordt niets naar `~/.claude` of het project geschreven.
2. In een sessie de werkstroom kiezen in de lijst naast de optimalisator, of voor een nieuwe sessie **Werkstroom starten…** kiezen in het palet (⌘K).
3. `/` typen om de fasen te zien.

![De pagina Werkstromen](workflows)

**Voor nieuwe sessies** op de pagina Werkstromen stelt een standaard in, en een profiel kan een eigen keuze maken. **Uit** wint aan beide kanten.

## De backlog

Issues zijn Markdown-bestanden die de agents schrijven en de app leest, alleen in een vertrouwd project:

![Het bord met de backlog van een project](board)

```
---
title: Search drafts
status: open        # open or done
type: afk           # afk: an agent may do it alone; human: it needs you
blockedBy: [001-store-a-draft]
---
```

Het **Bord** toont een rij voor elk vertrouwd project met een backlog, met een kaart voor elk issue in vier kolommen: **Backlog**, **In behandeling**, **In beoordeling** en **Klaar**. Een kaart toont de titel, het nummer, of een agent (AFK) of een mens het doet, en waarop het wacht. **Backlog** noemt eerst wat **Klaar voor een agent** is, dan wat **Zelf te doen** is, dan wat **Geblokkeerd** is. Een issue dat de app niet kan lezen, telt als een voor een mens. Een project met een backlog-map dat nog niet wordt vertrouwd, toont een rij met de knop **Project vertrouwen**; er wordt niets uit de map gelezen tot het project wordt vertrouwd. Is er nergens een backlog, dan meldt het Bord dat en biedt het **Workflow starten…** aan. Waar elk issue staat, volgt uit het bestand en de run; kaarten worden niet met de hand verplaatst. Gewone sessies staan er niet op: die staan in de zijbalk.

**Issue toevoegen** bovenaan de kolom Backlog van een rij schrijft een nieuw issue als het volgende bestand van de backlog. Een klik op een kaart opent het paneel ervan: de tekst van het issue, het bestand, waarop het wacht en wat het ophoudt, en de sessies die eraan werkten, die elk te openen zijn. Van daaruit kan:

- **Hieraan werken…** opent een eigen sessie voor het issue; zo wordt een issue voor een mens gedaan. Het eerste bericht staat in het invoerveld om na te kijken.
- **Als klaar markeren** of **Weer openen**.
- **Bewerken** wijzigt de titel, wie het doet, waarop het wacht en de tekst.
- **Verwijderen**, tenzij een ander open issue erop wacht.

Elke wijziging is een eigen commit, die de git-geschiedenis bewaart. Zolang een run het issue heeft, of het deed op een branch die nog niet is samengevoegd, staan de knoppen uit en zegt het paneel waarom.

Heeft een agent die aan een issue werkt een antwoord nodig, dan blijft de kaart in **In behandeling** met een duidelijke markering **Wacht op een beslissing**, en staat het verzoek, een goedkeuring of een vraag, op de kaart: het is daar te beantwoorden, of via **Bijbehorende sessie openen**. De kop van het Bord telt zulke issues, en een klik erop gaat naar het eerste.

In **In beoordeling** staat een issue op **Agent beoordeelt** zolang de tweede agent het leest, en op **Klaar voor QA** wanneer de eigen QA aan de beurt is: de kaart toont het begin van het antwoord van de review. **QA klaar** verplaatst hem naar **Klaar**; **Terugsturen…** laat het issue opnieuw doen, zie hieronder. Stopt een run bij een issue, dan gaat het terug naar **Backlog** met een rode notitie over de reden, tot de volgende run start.

**Klaar** toont de laatste vijf issues van een project, de nieuwste eerst; **Toon alle …** toont de rest. Het pijltje naast de naam van een project klapt de rij in, en die blijft ingeklapt, behalve dat een rij met een wachtend issue vanzelf opengaat. Met meerdere projecten toont de lijst in de kop er één of allemaal.

**Afgeronde archiveren** verwijdert afgeronde issues, en PRD's waarvan alle issues zijn afgerond, in een eigen commit, zodat latere agents niet op het verkeerde been worden gezet door verouderde documenten. De Git-geschiedenis bewaart ze: `git log -- backlog/` toont ze en `git show` haalt er een terug.

## De AFK-issues uitvoeren

**AFK-issues uitvoeren…** op het Bord, `/afk` of **AFK-issues uitvoeren: <project>** in het palet opent het dialoogvenster van de run. Dat toont de te doen issues, de profielen daarvoor en voor hun reviews, en de opdrachten die de run nodig zal hebben: de eigen Git-opdrachten en de tests en controles van het project.

- Issues die deze run moet overslaan zijn uit te vinken. Het venster zegt het als een aangevinkt issue wacht op een uitgevinkt issue.
- **Toestaan voor de sessies van deze run** laat die opdrachten zonder vragen draaien, alleen in de sessies van de run. Al het andere vraagt nog steeds en wacht in **Vraagt aandacht** op een antwoord.
- De run doet één issue tegelijk, elk in een nieuwe sessie, in een eigen Git-worktree en branch. De eigen checkout blijft zoals hij is. Hij kan er ook meerdere tegelijk doen; zie hieronder.
- Een issue is klaar als het bestand `status: done` zegt. Dan commit de run wat er over is en beoordeelt een tweede agent het, voordat het volgende issue begint.
- In een project met een **controle** (zie **Sessies en panelen**) is het issue pas klaar als ook die slaagt. Het dialoogvenster noemt de controle van het project, of biedt de eigen opdrachten van het project aan om uit te kiezen, zoals `make test`. Een mislukking gaat eerst terug naar de sessie van het issue; mislukt de controle na de laatste ronde nog steeds, dan is het issue weer open.
- Bereikt Claude Code midden in een issue, een review of een merge een limiet van het account, dan wacht de run tot die opnieuw begint, ook bij een weeklimiet, en gaat hij daarna verder in dezelfde sessie. Het Bord zegt welke limiet het is en wanneer die opnieuw begint. Om verder te gaan moet Freeloop open zijn en de computer wakker. Andere agents zeggen niet wanneer ze een limiet bereiken; daar stopt de run.
- De computer valt niet vanzelf in slaap zolang een run werkt of wacht op een limiet die binnen zes uur opnieuw begint. Dichtklappen kan hem toch laten slapen; de run gaat dan verder zodra hij wakker wordt. **Deze computer wakker houden zolang een run werkt** in Instellingen → Workflows zet dit uit.
- De run stopt als er geen AFK-issue gereed is, bij het maximum, als een budget is bereikt, als een sessie eindigt zonder haar issue als klaar te markeren, of als de controle van een issue blijft mislukken. **Pauzeren** en **Stoppen** staan op het Bord.

> De backlog moet eerst gecommit zijn: de run start vanaf de laatste commit.

Een planning kan 's nachts een run starten: in **Instellingen → Planningen** onder **Start** voor **Een AFK-run van de backlog** kiezen.

### Meerdere issues tegelijk

Staat **Issues tegelijk** in het dialoogvenster van de run boven 1, hoogstens op **Tegelijk** onder Instellingen → Workflows, dan werkt de run aan zoveel niet-geblokkeerde issues naast elkaar.

- Elk issue krijgt een nieuwe eigen worktree en branch, vertrokken vanaf de branch van de run. De branch van de run hoort bij een sessie met de naam **AFK run: <project>**, die zelf geen werk doet.
- Is een issue klaar en beoordeeld, dan komt het in de branch van de run. Kwam er niets tussen, dan zet de app de branch vooruit. Anders voegt een merge-sessie het samen, lost conflicten op en draait de tests, en de controle van het project moet slagen; de kaart zegt **Wacht op de merge**, daarna **Wordt samengevoegd in de run**.
- Pas dan is het issue **Klaar voor QA**, en pas dan starten de issues die het blokkeerde. De sessie wordt gearchiveerd; dat verwijdert haar worktree en behoudt haar branch.
- Het dialoogvenster biedt `git merge *` aan om toe te staan, bij de andere opdrachten. Zonder dat vraagt de merge-sessie en wacht ze op de kaart van het issue.
- Na een fout loopt de run af: hij start niets nieuws, laat de lopende issues afmaken en samenvoegen, stopt dan en zegt waarom. **Stoppen** beëindigt hem meteen, met zijn sessies.

> Meerdere tegelijk kost meer dan één tegelijk: elke worktree draait de setup van het project, en elke merge is een sessie. De kosten van de run zeggen hoeveel daarvan samenvoegen was.

## Het werk QA'en

Elk afgerond issue wacht in **Vraagt aandacht** als **Klaar voor QA**, met het antwoord van de review. De wijziging uitproberen en dan antwoorden op de kaart, in **Vraagt aandacht** of onder **Uitvoering tonen**:

- **QA klaar** als het klopt.
- **Terugsturen…** als het niet klopt, met wat er nog niet klopt. Dat komt aan het eind van het bestand van het issue, en een agent doet het opnieuw op de branch van de run, met een eigen review. Een beëindigde run gaat er weer voor verder. Is de worktree van de run weg en de branch samengevoegd, dan is het issue in plaats daarvan weer open in de backlog, voor de volgende run.

Zijn alle issues van een beëindigde run gecontroleerd, dan biedt de rij op het Bord **Branch van de run samenvoegen** aan, in de branch waarop de checkout staat. Een merge met conflicten wordt teruggedraaid. Tot dan start er geen andere run in het project: die zou uitgaan van de checkout, zonder dat werk. **Sessie van de run openen** ernaast toont de wijzigingen op het tabblad Diff en biedt daar ook een pull request aan.

## Eigen werkstromen toevoegen

Een bestand in de map `workflows` van de gegevensmap zetten. Het draait pas nadat het op de pagina Werkstromen met **Goedkeuren** is goedgekeurd, en elke wijziging van het bestand moet opnieuw worden goedgekeurd. Een werkstroom kan het vragen nooit uitzetten. `atOnce` onder `afk` bepaalt aan hoeveel issues de run tegelijk werkt.
