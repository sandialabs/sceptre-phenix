<template>
  <div class="content">
    <!-- CREATE -->
    <b-modal
      v-model="isCreateActive"
      @close="resetLocalUser"
      has-modal-card
      aria-role="dialog"
      aria-modal
      aria-label="Create a New User"
      close-button-aria-label="Close">
      <div class="modal-card" style="width: 25em">
        <header class="modal-card-head">
          <h2 class="modal-card-title">Create a New User</h2>
        </header>
        <section class="modal-card-body">
          <b-field
            label="User Name"
            label-for="user-create-username"
            :type="{ 'is-danger': userExists }"
            :message="{ 'User already exists': userExists }">
            <b-input
              ref="createUsername"
              id="user-create-username"
              :compat-fallthrough="false"
              type="text"
              autocomplete="off"
              v-model="user.username"
              minlength="4"
              maxlength="32"
              autofocus></b-input>
          </b-field>
          <b-field label="First Name" label-for="user-create-first-name">
            <b-input
              id="user-create-first-name"
              :compat-fallthrough="false"
              type="text"
              autocomplete="off"
              v-model="user.first_name"></b-input>
          </b-field>
          <b-field label="Last Name" label-for="user-create-last-name">
            <b-input
              id="user-create-last-name"
              :compat-fallthrough="false"
              type="text"
              autocomplete="off"
              v-model="user.last_name"></b-input>
          </b-field>
          <b-field
            label="Password"
            label-for="user-create-password"
            :type="createModalErrors.passwordErrorLevel">
            <b-input
              id="user-create-password"
              :compat-fallthrough="false"
              type="password"
              autocomplete="new-password"
              minlength="8"
              maxlength="32"
              :aria-invalid="
                createModalErrors.passwordErrorMessage ? 'true' : null
              "
              :aria-describedby="
                createModalErrors.passwordErrorMessage
                  ? 'user-create-password-error'
                  : null
              "
              v-model="user.password"></b-input>
            <template #message>
              <span
                v-if="createModalErrors.passwordErrorMessage"
                id="user-create-password-error"
                >{{ createModalErrors.passwordErrorMessage }}</span
              >
            </template>
          </b-field>
          <b-field
            label="Confirm Password"
            label-for="user-create-confirm-password">
            <b-input
              id="user-create-confirm-password"
              :compat-fallthrough="false"
              type="password"
              autocomplete="new-password"
              minlength="8"
              maxlength="32"
              v-model="user.confirmPassword"></b-input>
          </b-field>
          <b-field label="Role" label-for="user-create-role">
            <b-select
              id="user-create-role"
              :compat-fallthrough="false"
              v-model="user.role_name"
              expanded>
              <option v-for="(r, i) in roleNames" :key="i">
                {{ r }}
              </option>
            </b-select>
          </b-field>
          <!-- This padding isn't strictly necessary, but helps prevent tooltip from breaking view -->
          <b-field
            label="Resource Name(s)"
            label-for="user-create-resources"
            grouped
            style="padding-bottom: 20px">
            <b-input
              id="user-create-resources"
              :compat-fallthrough="false"
              type="text"
              autocomplete="off"
              aria-describedby="user-create-resources-help"
              v-model="user.resource_names"
              expanded></b-input>
            <!-- on the page body, so the card's scroll area does not cut it off -->
            <b-tooltip
              :label="resourceNamesHelp"
              :triggers="['hover', 'focus']"
              type="is-light"
              position="is-top"
              size="is-large"
              multilined
              append-to-body>
              <button
                type="button"
                class="users__help"
                aria-label="Help for resource names"
                aria-describedby="user-create-resources-help">
                <b-icon icon="question-circle"></b-icon>
              </button>
            </b-tooltip>
            <span id="user-create-resources-help" class="is-sr-only">{{
              resourceNamesHelp
            }}</span>
          </b-field>
        </section>
        <footer class="modal-card-foot buttons is-right">
          <button
            class="button is-light"
            @click="createUser"
            :disabled="!check_password_validity()">
            Create User
          </button>
        </footer>
      </div>
    </b-modal>
    <!-- EDIT -->
    <b-modal
      v-model="isEditActive"
      @close="resetLocalUser"
      has-modal-card
      aria-role="dialog"
      aria-modal
      :aria-label="`User ${user.username}`"
      close-button-aria-label="Close">
      <div class="modal-card" style="width: 25em">
        <header class="modal-card-head">
          <h2 class="modal-card-title">User {{ user.username }}</h2>
        </header>
        <section class="modal-card-body">
          <b-field label="First Name" label-for="user-edit-first-name">
            <b-input
              id="user-edit-first-name"
              :compat-fallthrough="false"
              type="text"
              autocomplete="off"
              v-model="user.first_name"
              autofocus></b-input>
          </b-field>
          <b-field label="Last Name" label-for="user-edit-last-name">
            <b-input
              id="user-edit-last-name"
              :compat-fallthrough="false"
              type="text"
              autocomplete="off"
              v-model="user.last_name"></b-input>
          </b-field>
          <!-- The user's current password. A password manager fills it only
               when users edit their own account. -->
          <b-field label="Password" label-for="user-edit-password">
            <b-input
              id="user-edit-password"
              :compat-fallthrough="false"
              type="password"
              :autocomplete="editingSelf ? 'current-password' : 'off'"
              v-model="user.password"></b-input>
          </b-field>
          <b-field label="New Password" label-for="user-edit-new-password">
            <b-input
              id="user-edit-new-password"
              :compat-fallthrough="false"
              type="password"
              autocomplete="new-password"
              minlength="8"
              maxlength="32"
              v-model="user.new_password"></b-input>
          </b-field>
          <b-field
            v-if="roleAllowed('users/roles', 'patch', user.username)"
            label="Role"
            label-for="user-edit-role">
            <b-select
              id="user-edit-role"
              :compat-fallthrough="false"
              v-model="user.role_name"
              expanded>
              <option v-for="(r, i) in roleNames" :key="i">
                {{ r }}
              </option>
            </b-select>
          </b-field>
          <!-- This padding isn't strictly necessary, but helps prevent tooltip from breaking view -->
          <b-field
            label="Resource Name(s)"
            label-for="user-edit-resources"
            grouped
            style="padding-bottom: 20px"
            v-if="roleAllowed('users/roles', 'patch', user.username)">
            <b-input
              id="user-edit-resources"
              :compat-fallthrough="false"
              type="text"
              autocomplete="off"
              aria-describedby="user-edit-resources-help"
              v-model="user.resource_names"
              expanded></b-input>
            <!-- on the page body, so the card's scroll area does not cut it off -->
            <b-tooltip
              :label="resourceNamesHelp"
              :triggers="['hover', 'focus']"
              type="is-light"
              position="is-top"
              size="is-large"
              multilined
              append-to-body>
              <button
                type="button"
                class="users__help"
                aria-label="Help for resource names"
                aria-describedby="user-edit-resources-help">
                <b-icon icon="question-circle"></b-icon>
              </button>
            </b-tooltip>
            <span id="user-edit-resources-help" class="is-sr-only">{{
              resourceNamesHelp
            }}</span>
          </b-field>
        </section>
        <footer class="modal-card-foot buttons is-right">
          <button class="button is-light" @click="updateUser">
            Update User
          </button>
        </footer>
      </div>
    </b-modal>
    <!-- TOKEN -->
    <b-modal
      v-model="isNewTokenActive"
      @close="resetLocalUser"
      has-modal-card
      aria-role="dialog"
      aria-modal
      :aria-label="`New token for ${user.username}`"
      close-button-aria-label="Close">
      <div class="modal-card" style="width: 25em">
        <header class="modal-card-head">
          <h2 class="modal-card-title">New token for {{ user.username }}</h2>
        </header>
        <section class="modal-card-body">
          <template v-if="user.token">
            <b-field label="Token" label-for="user-token-token">
              <b-input
                id="user-token-token"
                :compat-fallthrough="false"
                type="text"
                v-model="user.token"
                readonly></b-input>
            </b-field>

            <b-button
              size="is-small"
              icon-left="copy"
              aria-label="Copy token"
              @click="copy">
            </b-button>

            <b-field label="Expires" label-for="user-token-expires">
              <b-input
                id="user-token-expires"
                :compat-fallthrough="false"
                type="text"
                v-model="user.token_exp"
                readonly></b-input>
            </b-field>
          </template>
          <template v-else>
            <b-field label="Description" label-for="user-token-description">
              <b-input
                id="user-token-description"
                :compat-fallthrough="false"
                type="text"
                autocomplete="off"
                v-model="user.token_desc"
                autofocus></b-input>
            </b-field>
            <b-field label="Lifetime (days)" label-for="user-token-lifetime">
              <b-input
                id="user-token-lifetime"
                :compat-fallthrough="false"
                type="text"
                autocomplete="off"
                aria-describedby="user-token-lifetime-help"
                v-model="user.token_lifetime"></b-input>
            </b-field>
            <b-tooltip
              :label="tokenLifetimeHelp"
              :triggers="['hover', 'focus']"
              type="is-light"
              position="is-right"
              append-to-body>
              <button
                type="button"
                class="users__help"
                aria-label="Help for lifetime"
                aria-describedby="user-token-lifetime-help">
                <b-icon icon="question-circle"></b-icon>
              </button>
            </b-tooltip>
            <span id="user-token-lifetime-help" class="is-sr-only">{{
              tokenLifetimeHelp
            }}</span>
          </template>
        </section>
        <footer v-if="!user.token" class="modal-card-foot buttons is-right">
          <template v-if="user.proxy_token">
            <button v-if="isProxyTokenCopied" class="button is-light" disabled>
              Proxy Token Copied!
            </button>
            <button
              v-else
              class="button is-light"
              @click="copyProxyToken(user.proxy_token)">
              Copy Proxy Token
            </button>
          </template>
          <button class="button is-light" @click="createNewToken">
            Create Token
          </button>
        </footer>
      </div>
    </b-modal>
    <!-- BODY -->
    <b-field grouped position="is-right">
      <b-field expanded>
        <stat-strip label="User totals" :stats="totalsShown" />
      </b-field>
      <div
        v-if="paginationNeeded"
        class="control is-flex is-align-items-center">
        <b-switch v-model="table.isPaginated" size="is-small" type="is-light"
          >Paginate</b-switch
        >
      </div>
      <b-field :addons="false" class="has-addons">
        <b-input
          v-model="searchText"
          placeholder="Find a User"
          icon="search"
          aria-label="Find a User"></b-input>
        <p v-if="searchText" class="control">
          <button
            class="button input-button"
            aria-label="Clear user search"
            @click="searchText = ''">
            <b-icon icon="window-close"></b-icon>
          </button>
        </p>
      </b-field>
      <p v-if="roleAllowed('users', 'create')" class="control">
        <b-tooltip label="create a new user" type="is-light" position="is-left">
          <button
            class="button is-light"
            aria-label="Create a new user"
            @click="isCreateActive = true">
            <b-icon icon="plus"></b-icon>
          </button>
        </b-tooltip>
      </p>
    </b-field>
    <div>
      <b-table
        :data="filteredUsers"
        :paginated="table.isPaginated && paginationNeeded"
        aria-next-label="Next page"
        aria-previous-label="Previous page"
        aria-page-label="Page"
        aria-current-label="Current page"
        :per-page="table.perPage"
        v-model:current-page="table.currentPage"
        :pagination-simple="table.isPaginationSimple"
        :pagination-size="table.paginationSize"
        :default-sort-direction="table.defaultSortDirection"
        :default-sort="[table.sortColumn, table.sortOrder]"
        @sort="saveSort">
        <template #empty>
          <section class="section">
            <div class="content has-text-white has-text-centered">
              {{
                !loaded
                  ? loadingText('users')
                  : searchText
                    ? 'No users match your search'
                    : 'No users found'
              }}
            </div>
          </section>
        </template>
        <b-table-column
          field="username"
          label="User"
          sortable
          header-class="sort-inline"
          v-slot="props">
          <b-tooltip
            v-if="roleAllowed('users', 'patch', props.row.username)"
            label="change user settings"
            type="is-dark">
            <button
              type="button"
              class="plain-button link-button"
              @click="editUser(props.row.username)">
              {{ props.row.username }}
            </button>
          </b-tooltip>
          <template v-else>{{ props.row.username }}</template>
        </b-table-column>
        <b-table-column
          field="first_name"
          label="First Name"
          sortable
          header-class="sort-inline"
          v-slot="props">
          {{ props.row.first_name }}
        </b-table-column>
        <b-table-column
          field="last_name"
          label="Last Name"
          sortable
          header-class="sort-inline"
          v-slot="props">
          {{ props.row.last_name }}
        </b-table-column>
        <b-table-column
          field="role_name"
          label="Role"
          sortable
          header-class="sort-inline"
          v-slot="props">
          {{ props.row.role_name ? props.row.role_name : 'Not yet assigned' }}
        </b-table-column>
        <b-table-column label="Actions" width="150" centered v-slot="props">
          <b-tooltip
            v-if="userTokenAllowed(props.row.username)"
            class="action"
            :delay="500"
            label="create new user token"
            type="is-light"
            position="is-left"
            multilined>
            <button
              class="button is-light is-small"
              :aria-label="`Create token for ${props.row.username}`"
              @click="newToken(props.row.username)">
              <b-icon icon="key"></b-icon>
            </button>
          </b-tooltip>
          <b-tooltip
            v-if="roleAllowed('users', 'delete', props.row.username)"
            class="action"
            :delay="500"
            label="delete user"
            type="is-light"
            position="is-left"
            multilined>
            <button
              class="button is-light is-small"
              :aria-label="`Delete user ${props.row.username}`"
              @click="deleteUser(props.row.username)">
              <b-icon icon="trash"></b-icon>
            </button>
          </b-tooltip>
          <b-tooltip
            v-if="roleAllowed('users', 'patch', props.row.username)"
            class="action"
            :delay="500"
            label="edit user"
            type="is-light"
            position="is-left"
            multilined>
            <button
              class="button is-light is-small"
              :aria-label="`Edit user ${props.row.username}`"
              @click="editUser(props.row.username)">
              <b-icon icon="pencil"></b-icon>
            </button>
          </b-tooltip>
        </b-table-column>
      </b-table>
    </div>
    <b-loading
      :is-full-page="false"
      v-model="isWaiting"
      :can-cancel="false"></b-loading>
  </div>
</template>

<script>
  import { toRefs } from 'vue';
  import * as settingsApi from '@/api/settings.js';
  import * as usersApi from '@/api/users.js';
  import { uniq } from 'lodash-es';
  import { addWsHandler, removeWsHandler } from '@/utils/websocket';
  import { usePhenixStore } from '@/store';
  import { useTable } from '@/utils/useTable.js';
  import { useViewPrefs } from '@/utils/viewPrefs.js';
  import { roleAllowed, userTokenAllowed } from '@/utils/rbac.js';
  import { showError, useErrorNotification } from '@/utils/errorNotif';
  import {
    createPageLoader,
    loadingText,
    stillLoading,
  } from '@/utils/pageLoader.js';
  import { pageFetchers } from '@/utils/pageData.js';
  import { userTotals } from '@/utils/pageTotals.js';
  import StatStrip from '@/components/StatStrip.vue';

  // Resource names are typed space-separated and sent as a list.
  function splitResourceNames(names) {
    return (names ?? '').split(/\s+/).filter(Boolean);
  }

  export default {
    components: { StatStrip },
    setup() {
      const user = usePhenixStore().username;
      const { prefs } = useViewPrefs('users', user, { searchText: '' });
      return {
        ...useTable({
          name: 'users',
          user,
          sort: 'username',
          sortFields: ['username', 'first_name', 'last_name', 'role_name'],
        }),
        ...toRefs(prefs),
        roleAllowed,
        userTokenAllowed,
      };
    },
    beforeUnmount() {
      removeWsHandler(this.handleWs);
      this.loader.stop();
    },
    async created() {
      addWsHandler(this.handleWs);
      this.loader = createPageLoader({
        key: 'users',
        fetch: pageFetchers.users,
        apply: ({ users, roleNames }) => {
          this.users = users;
          this.roleNames = roleNames;
          this.loaded = true;
        },
      });
      this.loader.start();
      this.getPasswordRequirements();
    },
    computed: {
      // every user and the roles they hold, whatever the search
      totalsShown() {
        const totals = userTotals(this.users);
        const value = (n) => (stillLoading(this.loaded, this.users) ? '…' : n);
        return [
          {
            key: 'users',
            label: 'Users',
            value: value(totals.users),
            detail:
              totals.unassigned && this.loaded
                ? `(${totals.unassigned} without a role)`
                : '',
          },
          { key: 'roles', label: 'Roles', value: value(totals.roles) },
        ];
      },
      filteredUsers() {
        const text = this.searchText.trim().toLowerCase();
        if (!text) {
          return this.users;
        }

        return this.users.filter((u) =>
          [u.username, u.first_name, u.last_name, u.role_name].some((v) =>
            v?.toLowerCase().includes(text),
          ),
        );
      },
      // Whether the edit dialog shows the account of the signed-in user.
      editingSelf() {
        return this.user.username === usePhenixStore().username;
      },
      paginationNeeded() {
        return this.filteredUsers.length > this.table.perPage;
      },
    },
    watch: {
      searchText() {
        this.table.currentPage = 1;
      },
      // After the user changes the name, the form does not know if it is
      // taken.
      'user.username'() {
        this.userExists = false;
      },
    },

    methods: {
      loadingText,

      handleWs(msg) {
        // We only care about publishes pertaining to a user resource.
        if (msg.resource.type != 'user') {
          return;
        }

        let users = this.users;

        switch (msg.resource.action) {
          case 'create': {
            let user = msg.result;

            if (users.some((u) => u.username == user.username)) {
              break;
            }

            user.role_name = user.role?.name;
            users.push(user);

            this.users = [...users];

            this.$buefy.toast.open({
              message: 'The ' + msg.resource.name + ' user was created.',
              type: 'is-success',
            });

            break;
          }

          case 'update': {
            for (let i = 0; i < users.length; i++) {
              if (users[i].username == msg.resource.name) {
                let user = msg.result;

                user.role_name = user.role?.name;
                users[i] = user;

                break;
              }
            }

            this.users = [...users];

            this.$buefy.toast.open({
              message: 'The ' + msg.resource.name + ' user was updated.',
              type: 'is-success',
            });

            break;
          }

          case 'delete': {
            for (let i = 0; i < users.length; i++) {
              if (users[i].username == msg.resource.name) {
                users.splice(i, 1);
                break;
              }
            }

            this.users = [...users];

            this.$buefy.toast.open({
              message: 'The ' + msg.resource.name + ' user was deleted.',
              type: 'is-success',
            });

            break;
          }
        }
      },
      createUser() {
        for (let i = 0; i < this.users.length; i++) {
          if (this.users[i].username == this.user.username) {
            this.showUserExists();
            return;
          }
        }

        if (!this.user.username) {
          this.$buefy.toast.open({
            message: 'You must include a username',
            type: 'is-warning',
          });

          return;
        }

        if (!this.user.first_name) {
          this.$buefy.toast.open({
            message: 'You must include a first name',
            type: 'is-warning',
          });

          return;
        }

        if (!this.user.last_name) {
          this.$buefy.toast.open({
            message: 'You must include a last name',
            type: 'is-warning',
          });

          return;
        }

        if (!this.user.password) {
          this.$buefy.toast.open({
            message: 'You must include a password',
            type: 'is-warning',
          });

          return;
        }

        if (!this.check_password_validity(this.user.password)) {
          //check_password_validity
          this.$buefy.toast.open({
            message: 'Password does not meet requirements',
            type: 'is-warning',
          });
          return;
        }

        if (!this.user.confirmPassword) {
          this.$buefy.toast.open({
            message: 'You must include a password confirmation',
            type: 'is-warning',
          });

          return;
        }

        if (this.user.password != this.user.confirmPassword) {
          this.$buefy.toast.open({
            message: 'Your passwords do not match',
            type: 'is-warning',
          });

          return;
        }

        if (!this.user.role_name) {
          this.$buefy.toast.open({
            message: 'You must select a role',
            type: 'is-warning',
          });

          return;
        }

        // send a copy, so a failed request leaves the form as it was
        const { confirmPassword: _, ...user } = this.user;
        user.resource_names = splitResourceNames(user.resource_names);

        this.isWaiting = true;

        usersApi
          .createUser(user)
          .then((_) => {
            this.isWaiting = false;
            this.resetLocalUser();
            this.isCreateActive = false;
          })
          .catch((err) => {
            this.isWaiting = false;

            // A user the list did not show yet has the name.
            if (err.response?.status === 409) {
              this.showUserExists();

              return;
            }

            useErrorNotification(err);
          });
      },
      editUser(username) {
        const row = this.users.find((u) => u.username == username);
        if (!row) {
          return;
        }

        // edit a copy, so closing the dialog without saving changes nothing
        this.user = {
          ...row,
          resource_names: uniq(row.resource_names ?? []).join(' '),
        };

        this.isEditActive = true;
      },

      updateUser() {
        const store = usePhenixStore();
        if (
          store.username == this.user.username &&
          store.role.name != this.user.role_name
        ) {
          showError(
            'You cannot change the role of the user you are currently logged in as.',
          );

          this.resetLocalUser();
          this.isWaiting = false;
          this.isEditActive = false;

          return;
        }

        const { id: _, ...user } = this.user;
        user.resource_names = splitResourceNames(user.resource_names);

        this.isWaiting = true;

        // the dialog stays open until the change is saved, so a rejected
        // change can be corrected rather than typed again
        usersApi
          .updateUser(user.username, user)
          .then(() => {
            delete user.password;
            delete user.new_password;

            this.users = this.users.map((u) =>
              u.username == user.username ? { ...u, ...user } : u,
            );
            this.isEditActive = false;
            this.resetLocalUser();
          })
          .catch((err) => useErrorNotification(err))
          .finally(() => (this.isWaiting = false));
      },

      deleteUser(username) {
        if (username === usePhenixStore().username) {
          showError(
            'You cannot delete the user you are currently logged in as.',
          );

          return;
        }

        this.$buefy.dialog.confirm({
          title: 'Delete the User',
          message:
            'This will DELETE the ' +
            username +
            ' user. Are you sure you want to do this?',
          cancelText: 'Cancel',
          confirmText: 'Delete',
          type: 'is-danger',
          hasIcon: true,
          onConfirm: () => {
            this.isWaiting = true;

            usersApi
              .deleteUser(username)
              .then((_) => {
                let users = this.users;

                for (let i = 0; i < users.length; i++) {
                  if (users[i].username == username) {
                    users.splice(i, 1);
                    break;
                  }
                }
                this.users = [...users];
                this.isWaiting = false;
              })
              .catch((err) => {
                useErrorNotification(err);
                this.isWaiting = false;
              });
          },
        });
      },

      newToken(username) {
        this.user.username = username;

        let users = this.users;
        for (let i = 0; i < users.length; i++) {
          if (users[i].username == username) {
            this.user.proxy_token = users[i].proxy_token;
            break;
          }
        }

        this.isProxyTokenCopied = false;
        this.isNewTokenActive = true;
      },

      async createNewToken() {
        this.isWaiting = true;

        let data = {
          desc: this.user.token_desc,
          lifetime: this.user.token_lifetime,
        };

        usersApi
          .createUserToken(this.user.username, data)
          .then((resp) => {
            let token = resp.data;

            this.user.token = token.token;
            this.user.token_exp = token.exp;
          })
          .catch((err) => {
            useErrorNotification(err);
          })
          .finally(() => {
            this.isWaiting = false;
          });
      },

      copyProxyToken(token) {
        navigator.clipboard.writeText(atob(token));
        this.isProxyTokenCopied = true;
      },

      copy() {
        navigator.clipboard.writeText(this.user.token);
      },

      resetLocalUser() {
        this.user = {};
        this.userExists = false;
      },
      // Another user has the name: the User Name field says so, a toast
      // announces it, and focus goes back to the field.
      showUserExists() {
        this.userExists = true;
        this.$buefy.toast.open({
          message: 'User already exists',
          type: 'is-warning',
        });
        this.$refs.createUsername?.focus();
      },
      check_password_validity() {
        const password = this.user.password;
        if (password == undefined) {
          return true;
        }
        if (password.length == 0) {
          //don't want errors immediately on modal if they haven't typed in anything yet
          this.createModalErrors.passwordErrorMessage = null;
          this.createModalErrors.passwordErrorLevel = null;
          return true;
        }
        if (password.length < this.passwordReqs.min_length) {
          this.createModalErrors.passwordErrorMessage =
            'Password must be longer than ' +
            this.passwordReqs.min_length +
            ' characters.';
          this.createModalErrors.passwordErrorLevel = 'is-danger';
          return false;
        }
        if (!/[a-z]/.test(password) && this.passwordReqs.lowercase_req) {
          this.createModalErrors.passwordErrorMessage =
            'Password must contain a lowercase letter';
          this.createModalErrors.passwordErrorLevel = 'is-danger';
          return false;
        }
        if (!/[A-Z]/.test(password) && this.passwordReqs.uppercase_req) {
          this.createModalErrors.passwordErrorMessage =
            'Password must contain an uppercase letter';
          this.createModalErrors.passwordErrorLevel = 'is-danger';
          return false;
        }
        if (!/\d/.test(password) && this.passwordReqs.number_req) {
          this.createModalErrors.passwordErrorMessage =
            'Password must contain a number';
          this.createModalErrors.passwordErrorLevel = 'is-danger';
          return false;
        }
        if (!/\W/.test(password) && this.passwordReqs.symbol_req) {
          this.createModalErrors.passwordErrorMessage =
            'Password must contain a symbol';
          this.createModalErrors.passwordErrorLevel = 'is-danger';
          return false;
        }

        this.createModalErrors.passwordErrorMessage = null;
        this.createModalErrors.passwordErrorLevel = null;
        return true;
      },
      getPasswordRequirements() {
        settingsApi.getPasswordRequirements().then((response) => {
          this.passwordReqs = response.data;
        });
      },
    },

    data() {
      return {
        resourceNamesHelp:
          'resource names can include wildcards for broad assignment (ex. *inv*); they can also include `!` to not allow access to a resource (ex. !*inv*). VM and config names are namespaced (ex. exp1/vm1, Topology/foo) and `*` does not match `/`, so use patterns such as exp1/* or */vm1',
        tokenLifetimeHelp: 'number of days this token should be valid',
        roleNames: [],
        users: [],
        loaded: false,
        user: {},
        userExists: false,
        isCreateActive: false,
        isEditActive: false,
        isNewTokenActive: false,
        isProxyTokenCopied: false,
        isWaiting: false, // set while a change is being saved

        passwordReqs: {
          number_req: false,
          symbol_req: false,
          lowercase_req: false,
          uppercase_req: false,
          min_length: 8,
        },
        createModalErrors: {
          passwordErrorMessage: null,
          passwordErrorLevel: null,
        },
      };
    },
  };
</script>

<style scoped>
  /* The help icon is a button, so the keyboard can show its tooltip. */
  .users__help {
    display: inline-flex;
    align-items: center;
    height: 100%;
    padding: 0;
    border: 0;
    background: none;
    color: inherit;
    cursor: help;
  }

  /* Buefy fields keep their message slot; it shows only with an error. */
  .modal-card :deep(.help:empty) {
    display: none;
  }
</style>
