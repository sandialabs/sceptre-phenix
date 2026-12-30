<template>
  <div>
    <b-modal
      v-model="fileViewerModal.active"
      @close="resetFileViewerModal"
      has-modal-card>
      <div class="modal-card" style="width: 50em">
        <header class="modal-card-head">
          <h2 class="modal-card-title">
            {{ fileViewerModal.title }}
          </h2>
        </header>
        <section class="modal-card-body">
          <div class="control">
            <textarea
              class="textarea has-fixed-size file-viewer"
              rows="30"
              :aria-label="`Contents of ${fileViewerModal.title || 'the file'}`"
              v-model="fileViewerModal.contents"
              readonly></textarea>
          </div>
        </section>
        <footer class="modal-card-foot buttons is-right">
          <button class="button is-dark" @click="resetFileViewerModal">
            Exit
          </button>
        </footer>
      </div>
    </b-modal>
    <div
      v-if="selectedFiles.length > 0 || filesPaginationNeeded"
      class="files-bar">
      <!-- actions on the checked files; the bar above is full here -->
      <FileSelectionActions
        v-if="selectedFiles.length > 0"
        :count="selectedFiles.length"
        :can-download="canDownloadFiles"
        :can-delete="canDeleteFiles"
        :downloading="filesDownloading"
        :deleting="filesBulkDeleting"
        :archive="archiveJob"
        @download="downloadSelectedFiles"
        @delete="confirmDeleteSelectedFiles"
        @clear="clearFileSelection" />
      <b-field
        v-if="filesPaginationNeeded"
        class="files-paginate"
        grouped
        position="is-right">
        <div class="control is-flex">
          <b-switch
            v-model="filesTable.isPaginated"
            @update:modelValue="updateFiles()"
            size="is-small"
            type="is-light"
            >Paginate</b-switch
          >
        </div>
      </b-field>
    </div>
    <b-table
      :data="files"
      :paginated="filesTable.isPaginated && filesPaginationNeeded"
      aria-next-label="Next page"
      aria-previous-label="Previous page"
      aria-page-label="Page"
      aria-current-label="Current page"
      backend-pagination
      :total="filesTable.total"
      :per-page="filesTable.perPage"
      v-model:current-page="filesTable.currentPage"
      @page-change="onFilesPageChange"
      :pagination-simple="filesTable.isPaginationSimple"
      :pagination-size="filesTable.paginationSize"
      backend-sorting
      :default-sort-direction="filesTable.defaultSortDirection"
      default-sort="date"
      @sort="onFilesSort">
      <template #empty>
        <section class="section">
          <div class="content has-text-white has-text-centered">
            {{ filesEmptyText }}
          </div>
        </section>
      </template>
      <b-table-column v-if="filesSelectable" field="multiselect" label="">
        <template v-slot:header>
          <b-tooltip label="Select/Unselect All" type="is-dark">
            <b-checkbox
              v-model="allFilesSelected"
              :indeterminate="someFilesSelected"
              :disabled="files.length == 0">
              <span class="is-sr-only">Select all files</span>
            </b-checkbox>
          </b-tooltip>
        </template>
        <template v-slot:default="props">
          <b-checkbox v-model="selectedFiles" :native-value="props.row.path">
            <span class="is-sr-only">Select file {{ props.row.path }}</span>
          </b-checkbox>
        </template>
      </b-table-column>
      <b-table-column
        field="name"
        label="Name"
        sortable
        header-class="sort-inline"
        v-slot="props">
        <template v-if="props.row.plainText && canDownloadFiles">
          <b-tooltip label="view file" type="is-dark">
            <div class="field is-clickable">
              <button
                type="button"
                class="plain-button"
                aria-haspopup="dialog"
                :disabled="isViewingFile(props.row)"
                @click="viewFile(props.row)">
                {{ props.row.name }}
              </button>
            </div>
          </b-tooltip>
        </template>
        <template v-else-if="webSharkLink(props.row)">
          <b-tooltip label="Open in WebShark" type="is-dark">
            <div class="field is-clickable">
              <button
                type="button"
                class="plain-button"
                @click="openFileInWebShark(props.row)">
                {{ props.row.name }}
              </button>
            </div>
          </b-tooltip>
        </template>
        <template v-else>
          {{ props.row.name }}
        </template>
      </b-table-column>
      <b-table-column
        field="path"
        label="Path"
        sortable
        header-class="sort-inline"
        centered
        v-slot="props">
        <b-tooltip
          :label="filePath(props.row)"
          type="is-dark"
          :triggers="['hover', 'focus']">
          <button
            type="button"
            class="plain-button file-path-info"
            :aria-label="`Path: ${filePath(props.row)}`">
            <b-icon icon="info-circle" size="is-small" />
          </button>
        </b-tooltip>
      </b-table-column>
      <b-table-column field="categories" label="Category" v-slot="props">
        <b-taglist>
          <b-tag
            v-for="(c, index) in props.row.categories"
            :key="index"
            type="is-light"
            >{{ c }}</b-tag
          >
        </b-taglist>
      </b-table-column>
      <b-table-column
        field="date"
        label="Date"
        sortable
        header-class="sort-inline"
        centered
        v-slot="props">
        <time-with-age :time="props.row.date" />
      </b-table-column>
      <b-table-column
        field="size"
        label="Size"
        sortable
        header-class="sort-inline"
        centered
        v-slot="props">
        {{ formatFileSize(props.row.size) }}
      </b-table-column>
      <b-table-column
        field="actions"
        label="Actions"
        centered
        cell-class="nowrap-cell"
        v-slot="props">
        <div class="file-actions">
          <!-- first, the button that opens the file to read it; rows
               with no such button keep an invisible one in its place so
               every row's download button lines up -->
          <b-tooltip
            v-if="webSharkLink(props.row)"
            label="Open in WebShark"
            type="is-dark">
            <b-button
              tag="router-link"
              :to="webSharkLink(props.row)"
              class="button is-light is-small action"
              :icon-left="captureIcon"
              :aria-label="`Open ${props.row.name} in WebShark`">
            </b-button>
          </b-tooltip>
          <b-tooltip
            v-else-if="canDownloadFiles && isScreenFile(props.row.path)"
            label="play"
            type="is-dark">
            <!-- `opener` copies the session token to the new window -->
            <b-button
              tag="a"
              :href="playerHref($route.params.id, props.row.path)"
              target="_blank"
              rel="opener"
              class="button is-light is-small action"
              icon-left="film"
              :aria-label="`Play ${props.row.name}`">
            </b-button>
          </b-tooltip>
          <b-tooltip
            v-else-if="props.row.plainText && canDownloadFiles"
            label="view file"
            type="is-dark">
            <b-button
              class="button is-light is-small action file-view"
              icon-left="file-alt"
              :aria-label="`View ${props.row.name}`"
              aria-haspopup="dialog"
              :loading="isViewingFile(props.row)"
              @click="viewFile(props.row)">
            </b-button>
          </b-tooltip>
          <b-tooltip v-else :active="false">
            <b-button
              class="button is-light is-small action file-action-placeholder"
              icon-left="file-alt"
              tabindex="-1"
              aria-hidden="true">
            </b-button>
          </b-tooltip>
          <b-tooltip v-if="canDownloadFiles" label="download" type="is-dark">
            <b-button
              class="button is-light is-small action"
              icon-left="file-download"
              :aria-label="`Download ${props.row.name}`"
              :loading="isDownloadingFile(props.row)"
              @click="downloadFile(props.row)">
            </b-button>
          </b-tooltip>
          <b-tooltip v-if="canDeleteFiles" label="delete" type="is-dark">
            <b-button
              class="button is-danger is-small action file-delete"
              icon-left="trash"
              :aria-label="`Delete ${props.row.name}`"
              :loading="isDeletingFile(props.row)"
              :disabled="filesBulkDeleting"
              @click="confirmDeleteFile(props.row)">
            </b-button>
          </b-tooltip>
        </div>
      </b-table-column>
    </b-table>
  </div>
</template>

<script>
  import FileSaver from 'file-saver';

  import FileSelectionActions from '@/components/experiment/FileSelectionActions.vue';
  import TimeWithAge from '@/components/TimeWithAge.vue';
  import { CAPTURE_ICON } from '@/components/experiment/vmActions.js';
  import { isScreenFile, playerHref } from '@/recordings/recordings.js';
  import { usePhenixStore } from '@/store.js';
  import { useErrorNotification } from '@/utils/errorNotif';
  import { escapeHTML } from '@/utils/escapeHTML.js';
  import * as experimentFilesApi from '@/api/experimentFiles.js';
  import {
    downloadsAsBlob,
    experimentFileURL,
    keepListed,
    saveURL,
  } from '@/utils/experimentFiles.js';
  import { isActiveJob, useJobStore } from '@/utils/jobs.js';
  import { notifyOutcome } from '@/utils/operations.js';
  import { fileText } from '@/utils/fileText.js';
  import { formattingMixin } from '@/utils/formattingMixin.js';
  import { plural } from '@/utils/plural.js';
  import { roleAllowed } from '@/utils/rbac.js';
  import { useTable } from '@/utils/useTable.js';
  import { isCaptureRow, webSharkInstalled } from '@/utils/webshark.js';

  // how long a download the browser takes over keeps its button spinning
  const LINK_DOWNLOAD_SPIN_MS = 1500;

  // The Files tab of the running and stopped experiment pages: listing,
  // viewing, downloading and deleting the experiment's files. The search box
  // and category picker sit in the page's header, so the page passes them in
  // and calls reload() when either changes or the tab opens.
  export default {
    name: 'ExperimentFilesTab',
    expose: ['reload'],
    components: { FileSelectionActions, TimeWithAge },
    mixins: [formattingMixin],
    props: {
      filter: { type: String, default: '' },
      category: { type: String, default: null },
      // the name the table's Paginate setting is remembered under
      paginateKey: { type: String, required: true },
    },
    // categories: every category listed so far, for the page's picker
    // found: a search matched files, for the page's search history
    emits: ['categories', 'found'],

    setup(props) {
      const { table } = useTable({
        name: props.paginateKey,
        defaultSortDirection: 'desc',
        fields: { total: 0, sortColumn: 'date' },
      });
      return { filesTable: table, isScreenFile, playerHref };
    },

    beforeUnmount() {
      // an archive built after this is left to the jobs menu
      this.unmounted = true;
    },

    data() {
      return {
        categories: [],
        files: [],
        filesLoaded: false,
        fileViewerModal: {
          active: false,
          title: null,
          contents: null,
        },
        // paths of the checked rows
        selectedFiles: [],
        // paths of the rows being deleted one at a time
        deletingFiles: [],
        // paths of the rows being fetched to view, and to download
        viewingFiles: [],
        downloadingFiles: [],
        filesDownloading: false,
        filesBulkDeleting: false,
        // the ID of the job building the checked files' archive
        archiveJobID: null,
      };
    },

    computed: {
      canListFiles() {
        return roleAllowed('experiments/files', 'list', this.$route.params.id);
      },

      canDownloadFiles() {
        return roleAllowed('experiments/files', 'get', this.$route.params.id);
      },

      canDeleteFiles() {
        return roleAllowed(
          'experiments/files',
          'delete',
          this.$route.params.id,
        );
      },

      // capture files open in WebShark with the icon that starts captures
      captureIcon() {
        return CAPTURE_ICON;
      },

      // whether capture files get an Open in WebShark button
      canOpenInWebShark() {
        return (
          webSharkInstalled(usePhenixStore().features) && this.canDownloadFiles
        );
      },

      // whether the table has its checkbox column
      filesSelectable() {
        return this.canDownloadFiles || this.canDeleteFiles;
      },

      // the header checkbox: checks or clears every row shown
      allFilesSelected: {
        get() {
          return (
            this.files.length > 0 &&
            this.files.every((f) => this.selectedFiles.includes(f.path))
          );
        },
        set(on) {
          this.selectedFiles = on ? this.files.map((f) => f.path) : [];
        },
      },

      someFilesSelected() {
        return this.selectedFiles.length > 0 && !this.allFilesSelected;
      },

      // the archive job as the jobs store keeps it current
      archiveJob() {
        return this.archiveJobID
          ? (useJobStore().jobs[this.archiveJobID] ?? null)
          : null;
      },
      filesBusy() {
        return this.filesDownloading || this.filesBulkDeleting;
      },

      filesPaginationNeeded() {
        return this.filesTable.total > this.filesTable.perPage;
      },

      filesEmptyText() {
        if (!this.filesLoaded) return 'Loading files…';
        if (this.filter || this.category) return 'No files match your search';
        return 'This experiment has no files yet';
      },
    },

    methods: {
      filePath(file) {
        return `/phenix/images/${this.$route.params.id}/files/${file.path}`;
      },

      // lists the files once the page's new search or category has reached
      // this component
      async reload() {
        await this.$nextTick();
        this.updateFiles();
      },

      updateFiles() {
        if (!this.canListFiles) {
          return;
        }

        const params = {
          filter: this.filter,
          sortCol: this.filesTable.sortColumn,
          sortDir: this.filesTable.defaultSortDirection,
        };

        if (this.filesTable.isPaginated) {
          params.pageNum = this.filesTable.currentPage;
          params.perPage = this.filesTable.perPage;
        }

        // only the newest request's answer is shown, as an older one can
        // arrive after it
        const request = (this.filesRequestID = (this.filesRequestID ?? 0) + 1);
        const current = () => request === this.filesRequestID;

        experimentFilesApi
          .listExperimentFiles(this.$route.params.id, { params })
          .then(
            (response) => {
              if (!current()) return;
              this.filesLoaded = true;
              const files = response.data.files ?? [];
              this.filesTable.total = response.data.total ?? files.length;

              this.categories = this.getUniqueItems([
                ...this.categories,
                ...files.flatMap((f) => f.categories ?? []),
              ]);
              this.$emit('categories', this.categories);

              this.files = this.category
                ? files.filter((f) => f.categories?.includes(this.category))
                : files;

              this.pruneFileSelection();

              if (this.filter && this.files.length > 0) {
                this.$emit('found');
              }
            },
            (err) => {
              if (!current()) return;
              useErrorNotification(err);
              this.filesLoaded = true;
            },
          );
      },

      onFilesPageChange(page) {
        this.filesTable.currentPage = page;
        this.updateFiles();
      },

      onFilesSort(column, order) {
        this.filesTable.sortColumn = column;
        this.filesTable.defaultSortDirection = order;
        this.updateFiles();
      },

      isViewingFile(file) {
        return this.viewingFiles.includes(file.path);
      },

      isDownloadingFile(file) {
        return this.downloadingFiles.includes(file.path);
      },

      async viewFile(file) {
        if (this.isViewingFile(file)) return;
        this.viewingFiles = [...this.viewingFiles, file.path];

        try {
          const response = await experimentFilesApi.getExperimentFile(
            this.$route.params.id,
            file,
          );
          this.fileViewerModal.title = file.path;
          this.fileViewerModal.contents = fileText(file.name, response.data);
          this.fileViewerModal.active = true;
        } catch (err) {
          useErrorNotification(err);
        } finally {
          this.viewingFiles = this.viewingFiles.filter((p) => p != file.path);
        }
      },

      resetFileViewerModal() {
        this.fileViewerModal.active = false;
        this.fileViewerModal.title = null;
        this.fileViewerModal.contents = null;
      },

      // Saves a file in this tab: one of known size up to 256 MiB through a
      // request, its button spinning until it is done; a larger one through
      // the browser's own download, which shows its progress.
      async downloadFile(file) {
        if (this.isDownloadingFile(file)) return;
        this.downloadingFiles = [...this.downloadingFiles, file.path];
        const exp = this.$route.params.id;

        try {
          if (downloadsAsBlob(file)) {
            const response = await experimentFilesApi.downloadExperimentFile(
              exp,
              file,
            );
            FileSaver.saveAs(response.data, file.name);
          } else {
            saveURL(
              experimentFileURL(exp, file, usePhenixStore().token),
              file.name,
            );
            await new Promise((done) =>
              setTimeout(done, LINK_DOWNLOAD_SPIN_MS),
            );
          }
        } catch (err) {
          useErrorNotification(err);
        } finally {
          this.downloadingFiles = this.downloadingFiles.filter(
            (p) => p != file.path,
          );
        }
      },

      // the WebShark page for a row's capture file, or null when the row is
      // no capture file or WebShark cannot open it
      webSharkLink(file) {
        if (!this.canOpenInWebShark || file.isDir || !isCaptureRow(file)) {
          return null;
        }
        return {
          name: 'webshark',
          query: { exp: this.$route.params.id, file: file.path },
        };
      },

      openFileInWebShark(file) {
        this.$router.push(this.webSharkLink(file));
      },

      // drops selected rows the list no longer shows (another page, search,
      // or category, or deleted), so the toolbar acts only on rows one can
      // see
      pruneFileSelection() {
        this.selectedFiles = keepListed(this.selectedFiles, this.files);
      },

      clearFileSelection() {
        this.selectedFiles = [];
      },

      isDeletingFile(file) {
        return this.deletingFiles.includes(file.path);
      },

      // forgets deleted rows at once; the list is asked for again after
      removeFileRows(paths) {
        const gone = new Set(paths);
        const before = this.files.length;
        this.files = this.files.filter((f) => !gone.has(f.path));
        this.filesTable.total = Math.max(
          0,
          this.filesTable.total - (before - this.files.length),
        );
        this.selectedFiles = this.selectedFiles.filter((p) => !gone.has(p));
      },

      confirmDeleteFile(file) {
        this.$buefy.dialog.confirm({
          title: 'Delete File',
          message:
            `Delete <b>${escapeHTML(file.name)}</b>` +
            (file.path != file.name ? ` (${escapeHTML(file.path)})` : '') +
            ` from experiment ${escapeHTML(this.$route.params.id)}?` +
            ' It is removed from every cluster node and cannot be recovered.',
          cancelText: 'Cancel',
          confirmText: 'Delete',
          type: 'is-danger',
          hasIcon: true,
          onConfirm: () => this.deleteFile(file),
        });
      },

      async deleteFile(file) {
        if (this.isDeletingFile(file)) return;
        this.deletingFiles = [...this.deletingFiles, file.path];

        try {
          await experimentFilesApi.deleteExperimentFile(
            this.$route.params.id,
            file,
          );
          this.removeFileRows([file.path]);
          this.$buefy.toast.open({
            message: `Deleted ${file.name}`,
            type: 'is-success',
          });
          this.updateFiles();
        } catch (err) {
          useErrorNotification(err);
        } finally {
          this.deletingFiles = this.deletingFiles.filter((p) => p != file.path);
        }
      },

      confirmDeleteSelectedFiles() {
        const count = this.selectedFiles.length;
        if (count == 0) return;

        this.$buefy.dialog.confirm({
          title: 'Delete Files',
          message:
            `Delete <b>${plural(count, 'selected file')}</b> from experiment` +
            ` ${escapeHTML(this.$route.params.id)}? They are removed from every` +
            ' cluster node and cannot be recovered.',
          cancelText: 'Cancel',
          confirmText: `Delete ${plural(count, 'File')}`,
          type: 'is-danger',
          hasIcon: true,
          onConfirm: () => this.deleteSelectedFiles(),
        });
      },

      async deleteSelectedFiles() {
        const paths = [...this.selectedFiles];
        if (paths.length == 0 || this.filesBusy) return;
        this.filesBulkDeleting = true;

        try {
          const { deleted, failed } =
            await experimentFilesApi.deleteExperimentFiles(
              this.$route.params.id,
              paths,
            );
          this.removeFileRows(deleted);

          // the failed rows stay selected, to retry or download
          notifyOutcome(this.$buefy, {
            verbPast: 'Deleted',
            noun: 'file',
            items: paths.map((path) => {
              const failure = failed.find((f) => f.path === path);
              return failure
                ? { name: path, status: 'failed', error: failure.error }
                : { name: path, status: 'succeeded' };
            }),
          });
        } catch (err) {
          useErrorNotification(err);
        } finally {
          this.filesBulkDeleting = false;
          // whatever happened, show what is there now
          this.updateFiles();
        }
      },

      // Has the server build the checked files' archive in a background job,
      // whose progress the toolbar shows, then downloads it, unless it is
      // incomplete: that one waits for an explicit click on its warning
      // button. Leaving the page leaves the download to the jobs menu.
      async downloadSelectedFiles() {
        const paths = [...this.selectedFiles];
        if (paths.length == 0 || this.filesBusy) return;
        this.filesDownloading = true;

        try {
          const job = await experimentFilesApi.archiveExperimentFiles(
            this.$route.params.id,
            paths,
          );
          this.archiveJobID = job.id;
          const done = await useJobStore().whenDone(job.id);
          if (this.unmounted) return;

          if (done.artifact && !done.artifact.incomplete) {
            useJobStore().downloadArtifact(done);
          } else if (!done.artifact) {
            notifyOutcome(this.$buefy, {
              verbPast: 'Archived',
              noun: 'file',
              items: done.items ?? [],
            });
          }
        } catch (err) {
          useErrorNotification(err);
        } finally {
          this.filesDownloading = isActiveJob(this.archiveJob);
        }
      },
    },
  };
</script>

<style scoped>
  .file-actions {
    display: inline-flex;
    gap: 5px;
  }

  .file-action-placeholder {
    visibility: hidden;
  }

  .files-bar {
    display: flex;
    align-items: center;
    margin-bottom: 0.75rem;
  }

  .files-bar > .field {
    margin-bottom: 0;
  }

  .files-paginate {
    margin-left: auto;
  }

  /* the configs viewer's colors: white is 7.2:1 on #575757 */
  .file-viewer {
    background-color: #575757;
    color: #ffffff;
    font-family: monospace;
    white-space: pre;
  }
</style>
