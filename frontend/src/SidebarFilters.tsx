// The sidebar's search and filters (SES-004, SES-007, SES-013): the query, a menu of
// status, tag, archived and grouping, chips for what is on, and saved filters. Taken out
// of App.tsx, which lists the sessions they let through.
import { useState, type RefObject } from "react";
import { isEmpty, sameFilter, saveFilter, statusText, type SavedFilter, type SessionFilter } from "./filters.ts";
import { FilterIcon } from "./icons.tsx";
import { t, type PlainKey } from "./i18n.ts";

export type GroupBy = "project" | "date";

// The statuses the sidebar's filter offers, the first showing every one; the palette
// offers them too.
export const STATUS_CHOICES: [status: string, label: PlainKey][] = [
  ["", "sidebar.filter.anyStatus"],
  ["waiting_permission", "status.waitingPermission"],
  ["running", "status.running"],
  ["idle", "status.idle"],
  ["error", "status.error"],
];

export default function SidebarFilters({
  searchInput,
  query,
  setQuery,
  filterChips,
  groupBy,
  chooseGroupBy,
  statusFilter,
  setStatusFilter,
  tagsInUse,
  tagFilter,
  setTagFilter,
  showArchived,
  setShowArchived,
  savedFilters,
  filter,
  applyFilter,
  saveFilters,
}: {
  searchInput: RefObject<HTMLInputElement | null>;
  query: string;
  setQuery: (q: string) => void;
  // What is on, each with how to take it off.
  filterChips: { label: string; clear: () => void }[];
  groupBy: GroupBy;
  chooseGroupBy: (g: GroupBy) => void;
  statusFilter: string;
  setStatusFilter: (s: string) => void;
  tagsInUse: string[];
  tagFilter: string[];
  setTagFilter: (tags: string[]) => void;
  showArchived: boolean;
  setShowArchived: (on: boolean) => void;
  savedFilters: SavedFilter[];
  filter: SessionFilter;
  applyFilter: (f: SessionFilter) => void;
  saveFilters: (filters: SavedFilter[]) => void;
}) {
  const [filtersOpen, setFiltersOpen] = useState(false);
  // The name being typed for a new saved filter, while the field is open.
  const [filterName, setFilterName] = useState<string | null>(null);
  return (
    <div className="filters">
      <div className="filter-search">
        <input ref={searchInput} type="search" placeholder={t("sidebar.find")} aria-label={t("sidebar.find")} value={query} onChange={(e) => setQuery(e.target.value)} />
        <button
          className="ghost filter-toggle"
          aria-expanded={filtersOpen}
          aria-label={filterChips.length > 0 ? t("sidebar.filters.count", { count: filterChips.length }) : t("sidebar.filters")}
          title={t("sidebar.filters.title")}
          onClick={() => setFiltersOpen(!filtersOpen)}
        >
          <FilterIcon />
          {filterChips.length > 0 && <span aria-hidden="true">{filterChips.length}</span>}
        </button>
      </div>
      {!filtersOpen && filterChips.length > 0 && (
        <div className="saved-filters" role="group" aria-label={t("sidebar.filters.on")}>
          {filterChips.map((c) => (
            <span key={c.label} className="saved-filter saved-filter-on">
              <span className="saved-filter-name">{c.label}</span>
              <button className="saved-filter-remove" aria-label={t("sidebar.filter.remove", { label: c.label })} onClick={c.clear}>
                ×
              </button>
            </span>
          ))}
        </div>
      )}
      {filtersOpen && (
        <label className="row muted group-by">
          {t("sidebar.groupBy")}
          <select value={groupBy} onChange={(e) => chooseGroupBy(e.target.value as GroupBy)}>
            <option value="project">{t("sidebar.groupBy.project")}</option>
            <option value="date">{t("sidebar.groupBy.date")}</option>
          </select>
        </label>
      )}
      {filtersOpen && (
        <div className="row">
          <select value={statusFilter} onChange={(e) => setStatusFilter(e.target.value)} aria-label={t("sidebar.filter.status")}>
            {STATUS_CHOICES.map(([v, name]) => (
              <option key={v} value={v}>
                {t(name)}
              </option>
            ))}
          </select>
          {tagsInUse.length > 0 && (
            <select value={tagFilter[0] ?? ""} onChange={(e) => setTagFilter(e.target.value ? [e.target.value] : [])} aria-label={t("sidebar.filter.tag")}>
              <option value="">{t("sidebar.filter.anyTag")}</option>
              {tagsInUse.map((tag) => (
                <option key={tag} value={tag}>
                  #{tag}
                </option>
              ))}
            </select>
          )}
          <label className="row muted">
            <input type="checkbox" checked={showArchived} onChange={(e) => setShowArchived(e.target.checked)} /> {t("sidebar.filter.archived")}
          </label>
        </div>
      )}
      {filtersOpen && (savedFilters.length > 0 || !isEmpty(filter)) && (
        <div className="saved-filters" role="group" aria-label={t("sidebar.savedFilters")}>
          {savedFilters.map((f) => (
            <span key={f.name} className={`saved-filter ${sameFilter(f, filter) ? "saved-filter-on" : ""}`}>
              <button
                className="saved-filter-name"
                aria-pressed={sameFilter(f, filter)}
                title={[f.query, f.status && statusText(f.status), ...(f.tags ?? []).map((tag) => `#${tag}`)].filter(Boolean).join(" · ")}
                onClick={() => (sameFilter(f, filter) ? applyFilter({ query: "", status: "", tags: [] }) : applyFilter(f))}
              >
                {f.name}
              </button>
              <button className="saved-filter-remove" aria-label={t("sidebar.savedFilter.remove", { name: f.name })} onClick={() => saveFilters(savedFilters.filter((x) => x !== f))}>
                ×
              </button>
            </span>
          ))}
          {!isEmpty(filter) && !savedFilters.some((f) => sameFilter(f, filter)) && filterName === null && (
            <button className="link" onClick={() => setFilterName("")}>
              {t("sidebar.savedFilter.save")}
            </button>
          )}
          {filterName !== null && (
            <form
              className="row"
              onSubmit={(e) => {
                e.preventDefault();
                if (!filterName.trim()) return;
                saveFilters(saveFilter(savedFilters, filterName, filter));
                setFilterName(null);
              }}
            >
              <input
                autoFocus
                aria-label={t("sidebar.savedFilter.name")}
                placeholder={t("sidebar.savedFilter.namePlaceholder")}
                value={filterName}
                maxLength={40}
                onChange={(e) => setFilterName(e.target.value)}
                onKeyDown={(e) => e.key === "Escape" && setFilterName(null)}
              />
              <button type="submit" disabled={!filterName.trim()}>
                {t("common.save")}
              </button>
            </form>
          )}
        </div>
      )}
    </div>
  );
}
