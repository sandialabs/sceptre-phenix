import { computed, reactive, toRef, watch } from 'vue';
import { loadPaginate, savePaginate } from '@/utils/paginatePref.js';
import { useViewPrefs } from '@/utils/viewPrefs.js';

// A Buefy <b-table>'s paging and sort state for an Options API view's setup(),
// as `this.table`. { name } keeps the Paginate toggle in this browser (see
// paginatePref.js); { name, user, sort, sortFields } also keeps it and the sort
// for the user (see viewPrefs.js): bind :default-sort="[table.sortColumn,
// table.sortOrder]" and @sort="saveSort". { fields } adds other state.
export function useTable(options = {}) {
  const name = options.name;
  const defaultSortDirection = options.defaultSortDirection ?? 'asc';
  const remembered = name && 'user' in options;
  const saved = remembered
    ? useViewPrefs(
        `table-${name}`,
        options.user,
        {
          // null until the user toggles it, so a choice equal to the browser's stays
          isPaginated: null,
          sortColumn: options.sort ?? '',
          sortOrder: defaultSortDirection,
        },
        {
          rules: {
            isPaginated: (v) => typeof v === 'boolean',
            sortColumn: options.sortFields ?? [],
            sortOrder: ['asc', 'desc'],
          },
        },
      ).prefs
    : null;
  const browserPaginate = name ? loadPaginate(name) : false;

  const table = reactive({
    isPaginated: browserPaginate,
    perPage: 10,
    currentPage: 1,
    isPaginationSimple: true,
    paginationSize: 'is-small',
    defaultSortDirection,
    ...(saved && {
      isPaginated: computed({
        get: () => saved.isPaginated ?? browserPaginate,
        set: (on) => {
          saved.isPaginated = on;
        },
      }),
      sortColumn: toRef(saved, 'sortColumn'),
      sortOrder: toRef(saved, 'sortOrder'),
    }),
    ...options.fields,
  });

  if (name) {
    watch(
      () => table.isPaginated,
      (on) => savePaginate(name, on),
    );
  }

  // a table's sort event: the column and direction the user sorted by
  const saveSort = (field, order) => {
    table.sortColumn = field;
    table.sortOrder = order;
  };

  return { table, saveSort };
}
