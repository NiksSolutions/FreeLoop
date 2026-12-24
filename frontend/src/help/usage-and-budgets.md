# Usage and budgets

See what your sessions use and cost, and set budgets that warn you.

## Open the usage views

The **Usage** button in the sidebar opens the usage page. Drag it onto a pane to watch usage beside your sessions. In a pane, arrows step through Recent hours, Last 12 months, Tokens, By model and Efficiency.

Once anything used today has a price, or a budget is near, the sidebar also shows today's estimated cost.

## Read the charts

| Tab | Shows |
| --- | --- |
| Overview | The range's key figures, your budgets, agent limits, and the last 12 or 24 hours as model calls finish. |
| Tokens and cost | 7 days to 12 months, compared with the period before. |
| Activity, Approvals, Efficiency | The last 12 months as a calendar and what agents did, who decided each approval, what a turn and a commit take. |

![The usage page](usage)

A long table opens on its first rows, and **Show all** shows the rest. In a narrow window a table leaves out its secondary columns, so nothing scrolls sideways; the CSV export has every column.

On **Tokens and cost**, **Group by** splits the chart by token type, model, provider or agent, or project. Filters apply to every tab, and **Clear filters** removes them. **Export CSV…** saves the data.

## What estimated means

Freeloop counts the tokens of every model call, including those of external agents that report them. A cost is an estimate: tokens multiplied by a price in US dollars per million tokens.

Prices come from **Settings → Costs**. Anthropic, OpenAI and Google models use their official API list prices. A row you add under Prices comes first, so you can enter your own price or one for a model that isn't listed. A model can be a pattern such as `claude-*`, and the first matching row applies.

The list comes with the app, so a model newer than your version may have no price yet. **Update prices** fetches today's list prices from a public list on GitHub and says what changed. A new model's earlier usage is priced too. A changed price holds from that day, and earlier usage keeps the price it had.

- A model with no price counts as no cost. The page says how many tokens that is and offers **Add prices**.
- Some agents report no tokens for a turn, or only a total. A note says which, and the cost leaves those turns out.
- An agent that reports tokens but not its model, such as Gemini CLI, can be priced anyway. Set **Model it runs on** in its profile on the Profiles page.
- An agent may write a model's name another way than the price list does. A dot and a dash are read alike, so Copilot CLI's `claude-opus-5.5` is priced as `claude-opus-5-5`.
- A figure that leaves something out ends in **+**.

> If nothing in the range is priced, the Cost choice is disabled until you add a price.

## Agent limits

The Limits section of the **Overview** tab shows how much of an account limit an agent has reported using, when it resets and how old the report is. A limit can read **Close to the limit** or **Limit reached**. Once an agent has reported a few times, the tile also says when the limit would be reached at the recent pace, or about how full it will be when it resets. Use outside Freeloop is not in that pace.

Freeloop asks no vendor for these numbers. They come with an agent's own model calls, so a limit appears only after the agent's next call. API keys and local models report none.

## What a subscription is worth

If you pay for an agent by the month, such as Max for Claude Code, declare it under **Settings → Costs → Subscriptions**: click **Add a subscription**, then choose the agent and enter the plan and its price a month in US dollars.

The Subscriptions section of the **Efficiency** tab then shows, for each of the last six months, what the agent's work would have cost at API prices, how many times the plan's price that is, and the highest weekly limit the agent reported. The month in progress shows the amount so far and where it ends at this pace.

- Freeloop never reads an agent's sign-in, so it cannot tell a subscription from an API key. All of the agent's work counts, also any done on a key.
- Work with no price, and turns the agent reported no tokens for, are left out, and a note says so.

## What a commit costs

The **Efficiency** tab of the Usage page shows, week by week, what each commit a session made cost: the session's use since its commit before, its subagents' included. If the same kind of work starts costing more, or a percent of an agent's limit buys less, a model or a plan has changed.

- The median and the middle half are robust to the odd huge commit. **All spend per commit** and **Not followed by a commit** also count the work that never led to a commit.
- **Per 1% of** a limit is what a percent of it bought, at today's prices. Use elsewhere, such as the agent in a terminal, takes from the same limit unseen and makes a percent look cheaper.
- A change is named once the last 2 weeks and the 8 before each have enough commits. Until then the tab says it is too early.
- Click a week for its middle half, all spend per commit, lines per commit, what 1% of each limit bought, and its commits.

Commits made in a terminal, outside any session, are left out. **Export commits as CSV…** saves the list.

## Set budgets

A budget is an amount of estimated spending. Under **Settings → Costs → Budgets**, click **Add a budget** and set:

![Prices, budgets and the cost of the last 30 days](budgets)

| Field | Meaning |
| --- | --- |
| Period | Per day or Per month, in your local time. |
| Amount in US dollars | The limit. |
| For | Every session, or one profile. |

A budget counts only priced usage, and its line says what it leaves out. Each budget shows a meter on the Tokens and cost tab.

- From 80%, the usage page and the sidebar mark the budget as near, and you get a notification once per period if notifications are on.
- Once the amount is reached, the same happens again and the queue starts no new task under that budget.
- The queue also waits when an agent's limit is close or reached.

> Running sessions are never stopped. A budget warns and holds the queue, nothing more.
