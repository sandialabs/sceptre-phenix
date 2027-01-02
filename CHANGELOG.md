# [2027.01.02](https://github.com/sandialabs/sceptre-phenix/compare/v2026.12.21...v2027.01.02) - 2027-01-02

### 🚀 Features

- _(topology)_ add machine and vga hardware fields [_(51814df6)_](https://github.com/sandialabs/sceptre-phenix/commit/51814df6760449f81bfcb93e9681eb68513b364f) ([PR 617](https://github.com/sandialabs/sceptre-phenix/pull/617))

- _(workflow)_ add phenix workflow delete [_(be7dbf07)_](https://github.com/sandialabs/sceptre-phenix/commit/be7dbf07a826d7ae0c8997bf0d7ca71a9b239b38) ([PR 599](https://github.com/sandialabs/sceptre-phenix/pull/599))

- _(skills)_ add a plugin manifest, validation, an AI agents page, and llms.txt [_(c2f3aaf5)_](https://github.com/sandialabs/sceptre-phenix/commit/c2f3aaf5fff6ede36e61617b097ac70e43a1436e) ([PR 637](https://github.com/sandialabs/sceptre-phenix/pull/637))

- _(builder)_ add Mermaid downloads, label search, multi-select, and snapshot comparison [_(8a430e7c)_](https://github.com/sandialabs/sceptre-phenix/commit/8a430e7c843c7912b74663061d3057b26af521ec) ([PR 694](https://github.com/sandialabs/sceptre-phenix/pull/694))

- _(devcontainer)_ add a Linux development container [_(89758049)_](https://github.com/sandialabs/sceptre-phenix/commit/897580498b72d6cd7b1201fc1a114e3acdef61e2) ([PR 630](https://github.com/sandialabs/sceptre-phenix/pull/630))

### 🐛 Bug Fixes

- _(soh)_ speed up the Windows listener check [_(b106501d)_](https://github.com/sandialabs/sceptre-phenix/commit/b106501d867a364da61630ff1a4abba5e43d5baa) ([PR 716](https://github.com/sandialabs/sceptre-phenix/pull/716))

- _(ci)_ let Dependabot update the Go modules [_(e46866c7)_](https://github.com/sandialabs/sceptre-phenix/commit/e46866c77c7abd6c0f07cb8be85b38030013f758) ([PR 704](https://github.com/sandialabs/sceptre-phenix/pull/704))

- _(builder)_ correct twelve small bugs and test every line and branch [_(a328e9ef)_](https://github.com/sandialabs/sceptre-phenix/commit/a328e9effe9cc686ef0267f097b1fa2adb534e3e) ([PR 698](https://github.com/sandialabs/sceptre-phenix/pull/698))

- _(disk)_ refuse a reference-only rebase without a new backing image [_(1a722c16)_](https://github.com/sandialabs/sceptre-phenix/commit/1a722c169c9cee931aed467122eed4e226219588) ([PR 690](https://github.com/sandialabs/sceptre-phenix/pull/690))

- create reset-disk temp snapshots in the VM instance directory [_(161b699d)_](https://github.com/sandialabs/sceptre-phenix/commit/161b699d1974b3f06bb6140c7cf5e922b025a13a) ([PR 459](https://github.com/sandialabs/sceptre-phenix/pull/459))

- snapshot every drive of multi-disk VMs [_(8f99473d)_](https://github.com/sandialabs/sceptre-phenix/commit/8f99473d5a692c065df92243c7864e6f70509ed0) ([PR 459](https://github.com/sandialabs/sceptre-phenix/pull/459))

- _(web)_ open the file server without a sign-in under a development key [_(679fbeb4)_](https://github.com/sandialabs/sceptre-phenix/commit/679fbeb43a1d6fb6ab77a59ca1c05ea8e5440a0f) ([PR 636](https://github.com/sandialabs/sceptre-phenix/pull/636))

- _(web)_ refuse a sign-in when authentication is off, without a crash [_(d89b640a)_](https://github.com/sandialabs/sceptre-phenix/commit/d89b640a3d3198d61f0ec09bbc033f7eec0ba509) ([PR 636](https://github.com/sandialabs/sceptre-phenix/pull/636))

- _(experiment)_ keep changes that are stored while a triggered stage runs [_(dda5c7f6)_](https://github.com/sandialabs/sceptre-phenix/commit/dda5c7f6ff6e17da13fa2ce3b18cd5a4d50e2eed) ([PR 687](https://github.com/sandialabs/sceptre-phenix/pull/687))

- _(store)_ give each stored config a revision at the first start [_(3447b847)_](https://github.com/sandialabs/sceptre-phenix/commit/3447b847c9f0e2b3f4ffe21d940ffaeaa83ca677) ([PR 687](https://github.com/sandialabs/sceptre-phenix/pull/687))

- _(experiment)_ refuse config updates of an experiment that runs [_(43786e4a)_](https://github.com/sandialabs/sceptre-phenix/commit/43786e4a004fa90c9b3afd5dc7f00d64af5be4eb) ([PR 687](https://github.com/sandialabs/sceptre-phenix/pull/687))

- _(mm)_ run C2 commands once and keep them [_(a43a0fdd)_](https://github.com/sandialabs/sceptre-phenix/commit/a43a0fdd634b8f802eba4178553ce467888984fc) ([PR 680](https://github.com/sandialabs/sceptre-phenix/pull/680))

- _(serial)_ send each serial link's traffic on its own interface [_(35cedaa4)_](https://github.com/sandialabs/sceptre-phenix/commit/35cedaa4fcf064d020c1ae6572f9a834edca90b4) ([PR 701](https://github.com/sandialabs/sceptre-phenix/pull/701))

- _(startup)_ keep passwords out of the PowerShell log [_(b2211406)_](https://github.com/sandialabs/sceptre-phenix/commit/b22114061f2a1007fff158ced5be82c8d0188662) ([PR 699](https://github.com/sandialabs/sceptre-phenix/pull/699))

- _(experiment)_ keep VLAN IDs out of the VLAN aliases [_(9e38549b)_](https://github.com/sandialabs/sceptre-phenix/commit/9e38549ba6391a5177811584bde5f2c5c3128f92) ([PR 693](https://github.com/sandialabs/sceptre-phenix/pull/693))

- _(doctor)_ say that an image build skips a missing overlay directory [_(d5e74ffb)_](https://github.com/sandialabs/sceptre-phenix/commit/d5e74ffb02d96da9e10fe941100647cd093379ab) ([PR 635](https://github.com/sandialabs/sceptre-phenix/pull/635))

- _(app)_ read a stored phenix/startup-via-cc of 0 as false [_(1125dd33)_](https://github.com/sandialabs/sceptre-phenix/commit/1125dd33e93948b0802c58fbbf0704c581f79254) ([PR 635](https://github.com/sandialabs/sceptre-phenix/pull/635))

### 🚜 Refactor

- _(builder)_ shorten and correct the text of Builder [_(81aa3812)_](https://github.com/sandialabs/sceptre-phenix/commit/81aa3812bc2594f06090c8776395e57f9a6cbf58) ([PR 696](https://github.com/sandialabs/sceptre-phenix/pull/696))

### 📚 Documentation

- _(builder)_ cut the Builder documentation by a third [_(ce3979f3)_](https://github.com/sandialabs/sceptre-phenix/commit/ce3979f320980b7084ed39620e48c04a1d3125f5) ([PR 697](https://github.com/sandialabs/sceptre-phenix/pull/697))

- _(e2e)_ add the steps that build and start a server for the specs [_(741d4b42)_](https://github.com/sandialabs/sceptre-phenix/commit/741d4b4210624344629350b80bd3808c24cc63b0) ([PR 636](https://github.com/sandialabs/sceptre-phenix/pull/636))

- _(js)_ install the web UI modules with `npm ci` [_(ab790ab1)_](https://github.com/sandialabs/sceptre-phenix/commit/ab790ab1352ebc433e6cb9cbe15ae356184920c1) ([PR 636](https://github.com/sandialabs/sceptre-phenix/pull/636))

- _(examples)_ correct the stage names and the Go log file note [_(49587beb)_](https://github.com/sandialabs/sceptre-phenix/commit/49587beb88197a02983a20bd62adb14bf857f16f) ([PR 636](https://github.com/sandialabs/sceptre-phenix/pull/636))

- _(github)_ list each accepted commit type in the pull request template [_(feeca925)_](https://github.com/sandialabs/sceptre-phenix/commit/feeca925e699d057439e9c1a0e960fcb5f644a54) ([PR 636](https://github.com/sandialabs/sceptre-phenix/pull/636))

- _(settings)_ say that `settings unset --all` deletes the config file [_(d555ce13)_](https://github.com/sandialabs/sceptre-phenix/commit/d555ce13f41a348a11fdba1db4f22fd82a7851eb) ([PR 636](https://github.com/sandialabs/sceptre-phenix/pull/636))

- _(image)_ say where inject-miniexe reads the executable [_(57c4bc09)_](https://github.com/sandialabs/sceptre-phenix/commit/57c4bc092c4fc7f32291fd0488eb392b54c581f1) ([PR 700](https://github.com/sandialabs/sceptre-phenix/pull/700))

- _(agents)_ add four test rules for the web UI [_(4ea80d25)_](https://github.com/sandialabs/sceptre-phenix/commit/4ea80d2577219a603a77ab25d47cc7d8bbc684c5) ([PR 691](https://github.com/sandialabs/sceptre-phenix/pull/691))

- _(agents)_ pare the skills and AGENTS.md files down to rules and traps [_(5ae3767d)_](https://github.com/sandialabs/sceptre-phenix/commit/5ae3767dd28d67afd0caa3816e80bc3fb8aaf558) ([PR 635](https://github.com/sandialabs/sceptre-phenix/pull/635))

### 🧹 Chore

- _(ci)_ update the UI performance tools with Dependabot [_(4b6c7356)_](https://github.com/sandialabs/sceptre-phenix/commit/4b6c7356ea3c2d3bf51ad6976a2943780c1ee33c) ([PR 705](https://github.com/sandialabs/sceptre-phenix/pull/705))

- _(deps)_ bump pymdown-extensions in /docs in the pip group [_(78542150)_](https://github.com/sandialabs/sceptre-phenix/commit/785421500e3dfa6dc43c3a9d6e1edafd524666a1) ([PR 702](https://github.com/sandialabs/sceptre-phenix/pull/702))

- _(hooks)_ update the prek hooks, and golangci-lint to v2.15.0 [_(dca818e7)_](https://github.com/sandialabs/sceptre-phenix/commit/dca818e7e12f73e1402a38ca8832c85443ea2125) ([PR 637](https://github.com/sandialabs/sceptre-phenix/pull/637))

- _(hooks)_ install the commit message hook with `make install-dev` [_(7598cd98)_](https://github.com/sandialabs/sceptre-phenix/commit/7598cd9813f9415acc7d24306472d2d5d85754f6) ([PR 636](https://github.com/sandialabs/sceptre-phenix/pull/636))

- _(js)_ remove the knip config file that knip does not read [_(cfb5a590)_](https://github.com/sandialabs/sceptre-phenix/commit/cfb5a590c9dfcd32d9da5397c6613996741282cc) ([PR 636](https://github.com/sandialabs/sceptre-phenix/pull/636))

- _(codeowners)_ give the Builder paths one owner [_(a561c410)_](https://github.com/sandialabs/sceptre-phenix/commit/a561c4104864ee2e58545ab21c27336ac7d18d90) ([PR 635](https://github.com/sandialabs/sceptre-phenix/pull/635))

### ⏩ CI/CD

- _(lint)_ run the Go tests that read the docs for a docs change [_(f8035dc2)_](https://github.com/sandialabs/sceptre-phenix/commit/f8035dc2daede6f3359592bed67d92c65dffeecf) ([PR 695](https://github.com/sandialabs/sceptre-phenix/pull/695))

- cut the runner time of pull request checks [_(91b9cd0d)_](https://github.com/sandialabs/sceptre-phenix/commit/91b9cd0de412b3d4b8d5cd5c170bbe22cefe3962) ([PR 692](https://github.com/sandialabs/sceptre-phenix/pull/692))

# [2026.12.21](https://github.com/sandialabs/sceptre-phenix/compare/v2026.12.18...v2026.12.21) - 2026-12-21

### 🚀 Features

- _(topology)_ add phenix topology command and REST API for network segments [_(61df5c50)_](https://github.com/sandialabs/sceptre-phenix/commit/61df5c50f2757b0ba763042b8d3377da46435790) ([PR 669](https://github.com/sandialabs/sceptre-phenix/pull/669))

- _(mm)_ return each VM's MACs from GetVMInfo [_(e07ec33c)_](https://github.com/sandialabs/sceptre-phenix/commit/e07ec33cc303a24a19d4b7061fed809744ae39fb) ([PR 682](https://github.com/sandialabs/sceptre-phenix/pull/682))

### 🐛 Bug Fixes

- _(app)_ keep a stop made while a post-start app runs [_(6e2cfca4)_](https://github.com/sandialabs/sceptre-phenix/commit/6e2cfca4e7a41e9c0f98b6c5e7f01f753fa9b443) ([PR 676](https://github.com/sandialabs/sceptre-phenix/pull/676))

- _(tmpl)_ lease DHCP addresses with dhcpcd when dhclient is missing [_(3465be71)_](https://github.com/sandialabs/sceptre-phenix/commit/3465be716a15edba949e69080d42b2c39630a2af) ([PR 679](https://github.com/sandialabs/sceptre-phenix/pull/679))

### 📚 Documentation

- _(scorch)_ rewrite the AI-written Scorch text in plain English [_(fb22b147)_](https://github.com/sandialabs/sceptre-phenix/commit/fb22b14775ab2c8803c85c9e7f3083831e8a6173) ([PR 678](https://github.com/sandialabs/sceptre-phenix/pull/678))

- _(scorch)_ fix the tap note and the snort time field [_(2b92a806)_](https://github.com/sandialabs/sceptre-phenix/commit/2b92a806703fd59f117830dd3706e135b4be6d21) ([PR 677](https://github.com/sandialabs/sceptre-phenix/pull/677))

# [2026.12.18](https://github.com/sandialabs/sceptre-phenix/compare/v2026.12.02...v2026.12.18) - 2026-12-18

### 🚀 Features

- _(web)_ show the post-launch stage in start progress [_(4b323665)_](https://github.com/sandialabs/sceptre-phenix/commit/4b3236651ad7ce336996208b48fbe622b339aa40) ([PR 671](https://github.com/sandialabs/sceptre-phenix/pull/671))

- _(app)_ add a post-launch stage for apps [_(8fa8a9de)_](https://github.com/sandialabs/sceptre-phenix/commit/8fa8a9de43c9a1c9af1a062249a6828e3a9de9a2) ([PR 671](https://github.com/sandialabs/sceptre-phenix/pull/671))

- _(config)_ set a config field from the command line with --set [_(50512443)_](https://github.com/sandialabs/sceptre-phenix/commit/50512443ed6ed7871043775db6cf9d231fc78780) ([PR 661](https://github.com/sandialabs/sceptre-phenix/pull/661))

- _(vrouter)_ accept hostname|iface in place of a host IP address [_(264690d1)_](https://github.com/sandialabs/sceptre-phenix/commit/264690d1074340cd010b911953d63ebdc2bb2cc1) ([PR 616](https://github.com/sandialabs/sceptre-phenix/pull/616))

- _(experiment)_ start, stop, and restart all experiments at the same time [_(17898948)_](https://github.com/sandialabs/sceptre-phenix/commit/178989487acf7f3fb4ea4b654d018f566a1a0b37) ([PR 641](https://github.com/sandialabs/sceptre-phenix/pull/641))

- _(packages)_ publish phenix images for arm64 [_(e1c59a2e)_](https://github.com/sandialabs/sceptre-phenix/commit/e1c59a2e0c4612b920f0a086d967f29422c9ef73) ([PR 631](https://github.com/sandialabs/sceptre-phenix/pull/631))

- _(hosts)_ show the QEMU version of each cluster host [_(080b7e1e)_](https://github.com/sandialabs/sceptre-phenix/commit/080b7e1e672dc8ac36dd9c03e3ed53314e69a89c) ([PR 618](https://github.com/sandialabs/sceptre-phenix/pull/618))

- _(build)_ build phenix for the host platform and add make dev [_(2d9e4801)_](https://github.com/sandialabs/sceptre-phenix/commit/2d9e4801c36a1a5ecf6443d0bdebf1ce2d340f45) ([PR 629](https://github.com/sandialabs/sceptre-phenix/pull/629))

- _(topology)_ launchable VM names helper [_(14d1b078)_](https://github.com/sandialabs/sceptre-phenix/commit/14d1b0785d012a3c8a39109c3c967c126394d518) ([PR 593](https://github.com/sandialabs/sceptre-phenix/pull/593))

### 🐛 Bug Fixes

- _(experiment)_ stop a start's wait once it no longer owns the start [_(24e14f32)_](https://github.com/sandialabs/sceptre-phenix/commit/24e14f3246e7a4ba79c9211a128123f327c5c49a) ([PR 674](https://github.com/sandialabs/sceptre-phenix/pull/674))

- _(experiment)_ refuse to stop an experiment that is starting [_(6df0edce)_](https://github.com/sandialabs/sceptre-phenix/commit/6df0edce02c0ce5a77ce752c0430081dd90e08f9) ([PR 672](https://github.com/sandialabs/sceptre-phenix/pull/672))

- _(auth)_ keep every proxy JWT session of a user signed in [_(8dffab46)_](https://github.com/sandialabs/sceptre-phenix/commit/8dffab46072ebacc1b9de8311b1d599dd568d877) ([PR 634](https://github.com/sandialabs/sceptre-phenix/pull/634))

- _(scorch)_ keep stage nodes stageless so the CLI reads the run's status [_(e68377f7)_](https://github.com/sandialabs/sceptre-phenix/commit/e68377f7b7235cff9a26989c6558d2f271965086) ([PR 656](https://github.com/sandialabs/sceptre-phenix/pull/656))

- _(tmpl)_ quote credentials in startup and VyOS scripts [_(5bc5032c)_](https://github.com/sandialabs/sceptre-phenix/commit/5bc5032cff8cf69cf86b1955b7f3bb0522e9918c) ([PR 663](https://github.com/sandialabs/sceptre-phenix/pull/663))

- _(vrouter)_ let post-start run again on a running router [_(40b8d5d5)_](https://github.com/sandialabs/sceptre-phenix/commit/40b8d5d5bb3ede9f0c3117f2b4ce40be6a7f3021) ([PR 657](https://github.com/sandialabs/sceptre-phenix/pull/657))

- _(experiment)_ delete the startup scripts staged for C2 with the experiment [_(cfbb9599)_](https://github.com/sandialabs/sceptre-phenix/commit/cfbb9599584bb0474457f298683e3f03e924fec0) ([PR 655](https://github.com/sandialabs/sceptre-phenix/pull/655))

- _(experiment)_ run the apps' cleanup when a start fails [_(e3feddda)_](https://github.com/sandialabs/sceptre-phenix/commit/e3fedddac8d7f9b071989b532c23d930a3b3caac) ([PR 660](https://github.com/sandialabs/sceptre-phenix/pull/660))

- _(vm)_ stop a subnet capture from truncating an earlier one [_(70cf0db1)_](https://github.com/sandialabs/sceptre-phenix/commit/70cf0db1da9ec0db4d34b839554cc198c2546aad) ([PR 654](https://github.com/sandialabs/sceptre-phenix/pull/654))

- _(experiment)_ check the VLAN range at create and render an open end [_(d4b08134)_](https://github.com/sandialabs/sceptre-phenix/commit/d4b0813437c715044e5032eaad5632d9235f0129) ([PR 653](https://github.com/sandialabs/sceptre-phenix/pull/653))

- _(cmd)_ refuse VM changes of a stopped experiment [_(3c72d2f1)_](https://github.com/sandialabs/sceptre-phenix/commit/3c72d2f176f9788740067c726b0758ba96e61c82) ([PR 652](https://github.com/sandialabs/sceptre-phenix/pull/652))

- _(vm)_ kill a paused VM before resetting disk [_(0e671213)_](https://github.com/sandialabs/sceptre-phenix/commit/0e671213b42612127d1154b05a9439c9004ea7f8) ([PR 607](https://github.com/sandialabs/sceptre-phenix/pull/607))

- _(vm)_ quote injection paths when redeploying [_(741dc60f)_](https://github.com/sandialabs/sceptre-phenix/commit/741dc60f7dc744cfdef39a26c9bda107f5638c8d) ([PR 651](https://github.com/sandialabs/sceptre-phenix/pull/651))

- _(web)_ answer 409 for a screenshot of a paused VM [_(2fbf3d18)_](https://github.com/sandialabs/sceptre-phenix/commit/2fbf3d18237d1f0d99434abe2f845dd982775b14) ([PR 649](https://github.com/sandialabs/sceptre-phenix/pull/649))

- _(web)_ answer 409 for subnet captures of a stopped experiment [_(a1b51cd3)_](https://github.com/sandialabs/sceptre-phenix/commit/a1b51cd3aba5681b29a3c6ea27c56194c054e79f) ([PR 648](https://github.com/sandialabs/sceptre-phenix/pull/648))

- _(vm)_ report an external node's state when getting one VM [_(f567a7ef)_](https://github.com/sandialabs/sceptre-phenix/commit/f567a7ef2a866782bec6790e3606ef6e6521180d) ([PR 647](https://github.com/sandialabs/sceptre-phenix/pull/647))

- _(experiment)_ unmount VM filesystems before the stop clears the namespace [_(0740f660)_](https://github.com/sandialabs/sceptre-phenix/commit/0740f660fe52b670da8daf92b3ff4750c85277a5) ([PR 646](https://github.com/sandialabs/sceptre-phenix/pull/646))

- _(app)_ skip the minimega work of the built-in apps in a dry run [_(ffccdf0a)_](https://github.com/sandialabs/sceptre-phenix/commit/ffccdf0a1ff51e6a855f1adb53b9a62fe449211e) ([PR 643](https://github.com/sandialabs/sceptre-phenix/pull/643))

- _(ui)_ fix Prettier formatting, BuilderDrafts focus lookup, and flaky viewer test [_(899df5f3)_](https://github.com/sandialabs/sceptre-phenix/commit/899df5f336a5441c9bb317c6389543c54494994b) ([PR 640](https://github.com/sandialabs/sceptre-phenix/pull/640))

- _(docker)_ bump vmdb2 so images keep the resolv.conf link [_(90c081a0)_](https://github.com/sandialabs/sceptre-phenix/commit/90c081a02f12995fb719b1ba3f4076aa69a6f456) ([PR 613](https://github.com/sandialabs/sceptre-phenix/pull/613))

- _(image)_ fall back to the release's own mirrors during image builds [_(b2fbe861)_](https://github.com/sandialabs/sceptre-phenix/commit/b2fbe861dccad91517b943914ffbb56d68bf8420) ([PR 614](https://github.com/sandialabs/sceptre-phenix/pull/614))

- _(capture)_ read a stream's host from minimega's member column [_(b7457b94)_](https://github.com/sandialabs/sceptre-phenix/commit/b7457b947086833bf4086489f2878d0c01b48055) ([PR 622](https://github.com/sandialabs/sceptre-phenix/pull/622))

- _(cmd)_ create the system log directory only when phenix writes the log [_(d8d08aca)_](https://github.com/sandialabs/sceptre-phenix/commit/d8d08acaad5c411bcde8627ae40134137d070277) ([PR 629](https://github.com/sandialabs/sceptre-phenix/pull/629))

- _(ci)_ create the Debian SBOM unpack directory before unpacking [_(4dd2840f)_](https://github.com/sandialabs/sceptre-phenix/commit/4dd2840fa3df90e06c7635744f3039f533a1708a) ([PR 624](https://github.com/sandialabs/sceptre-phenix/pull/624))

- _(ci)_ create the SBOM directory before the release SBOM steps [_(7643c5a9)_](https://github.com/sandialabs/sceptre-phenix/commit/7643c5a9384cf8ea575b0da9c2f4d5ade0aae59b) ([PR 623](https://github.com/sandialabs/sceptre-phenix/pull/623))

### 📚 Documentation

- _(agents)_ fix stale lint commands, add the minimega expansion rule [_(96b711ee)_](https://github.com/sandialabs/sceptre-phenix/commit/96b711ee2a6dc509b01368e0a616247dbf78e2b0) ([PR 628](https://github.com/sandialabs/sceptre-phenix/pull/628))

### 🧪 Testing

- _(web)_ ignore schedule broadcasts from earlier tests [_(bc20080d)_](https://github.com/sandialabs/sceptre-phenix/commit/bc20080d7a238892d730b81d6086d3edcc096913) ([PR 675](https://github.com/sandialabs/sceptre-phenix/pull/675))

- _(mm)_ wait for the held disk reply before the next test runs [_(682bd80b)_](https://github.com/sandialabs/sceptre-phenix/commit/682bd80b254eabc7c567f48252d979314705a26d) ([PR 634](https://github.com/sandialabs/sceptre-phenix/pull/634))

- _(scorch)_ check stage nodes and components in the stage node test [_(7de21e51)_](https://github.com/sandialabs/sceptre-phenix/commit/7de21e510c1d71062858638c8887e25f4e596947) ([PR 665](https://github.com/sandialabs/sceptre-phenix/pull/665))

- _(vrouter)_ expect the clear command in the host address test [_(037d1925)_](https://github.com/sandialabs/sceptre-phenix/commit/037d1925bc60d25abff20e1e22bfca74770e2c6f) ([PR 666](https://github.com/sandialabs/sceptre-phenix/pull/666))

- _(web)_ ignore broadcasts queued before the broker client registers [_(8d0fc4a7)_](https://github.com/sandialabs/sceptre-phenix/commit/8d0fc4a770cd9717e33fc69132cc3353332e0a52) ([PR 603](https://github.com/sandialabs/sceptre-phenix/pull/603))

### 🧹 Chore

- _(deps)_ bump the npm group across 2 directories with 7 updates [_(94825aee)_](https://github.com/sandialabs/sceptre-phenix/commit/94825aee736e3cd8b962d68452be511890d146c2) ([PR 668](https://github.com/sandialabs/sceptre-phenix/pull/668))

- _(ntp)_ shorten windows MinPollnterval to 64s [_(5e772cd2)_](https://github.com/sandialabs/sceptre-phenix/commit/5e772cd2a18f7661ff4a96061ba4002cb0cc6412) ([PR 645](https://github.com/sandialabs/sceptre-phenix/pull/645))

- _(deps)_ bump the github-actions group across 1 directory with 2 updates [_(d86accfb)_](https://github.com/sandialabs/sceptre-phenix/commit/d86accfbc8ef60a3d35ffe229e9123e95866d93f) ([PR 642](https://github.com/sandialabs/sceptre-phenix/pull/642))

- _(deps)_ bump the npm group across 1 directory with 11 updates [_(ca3d5d70)_](https://github.com/sandialabs/sceptre-phenix/commit/ca3d5d705e993faba66073ed41166a08fd45c268) ([PR 640](https://github.com/sandialabs/sceptre-phenix/pull/640))

- _(deps)_ bump the github-actions group with 2 updates [_(09a512f8)_](https://github.com/sandialabs/sceptre-phenix/commit/09a512f8fe267e7b61d8bdd459932b787a03c8ad) ([PR 639](https://github.com/sandialabs/sceptre-phenix/pull/639))

- _(deps)_ bump the pip group in /docs with 2 updates [_(42336f05)_](https://github.com/sandialabs/sceptre-phenix/commit/42336f0541e65caff9a8311759df68313dcf505a) ([PR 638](https://github.com/sandialabs/sceptre-phenix/pull/638))

- _(deps)_ bump the github-actions group with 2 updates [_(ecc9ad91)_](https://github.com/sandialabs/sceptre-phenix/commit/ecc9ad91cf93e948bcf01e8cee7feb1887d78ec4) ([PR 605](https://github.com/sandialabs/sceptre-phenix/pull/605))

- _(deps)_ bump the pip group in /docs with 2 updates [_(36f50c2b)_](https://github.com/sandialabs/sceptre-phenix/commit/36f50c2b622cf948a11532a869c8a4ea7c73b51a) ([PR 604](https://github.com/sandialabs/sceptre-phenix/pull/604))

- _(deps)_ bump the npm group across 1 directory with 9 updates [_(5b3525b9)_](https://github.com/sandialabs/sceptre-phenix/commit/5b3525b9e87dc3b46b4ab6d4fb6e79b78cc5e61f) ([PR 594](https://github.com/sandialabs/sceptre-phenix/pull/594))

### ⏩ CI/CD

- run harden-runner in audit mode in each workflow job [_(6a1e0b3a)_](https://github.com/sandialabs/sceptre-phenix/commit/6a1e0b3a9d4f0f1efe7b8cb99bbd6affdc84f868) ([PR 632](https://github.com/sandialabs/sceptre-phenix/pull/632))

# [2026.12.02](https://github.com/sandialabs/sceptre-phenix/compare/v2026.11.12...v2026.12.02) - 2026-12-02

### ❌ Breaking

_(cli)_ [**breaking**]: add variables from flags and env files [_(d4af5860)_](https://github.com/sandialabs/sceptre-phenix/commit/d4af5860d7b614c64ef999950184d5035167e308) ([PR 576](https://github.com/sandialabs/sceptre-phenix/pull/576))

> phenix workflow apply, config create, config apply, config diff and experiment
> create fill in the ${NAME} placeholders of their files from -e/--env, then
> from the env files of --env-file, then from the shell without its PHENIX_
> variables. workflow apply also reads the .env file of the topology directory.
> experiment create also fills in a topology file that includeTopologies names
> by a path. The new phenix workflow render prints each config after
> substitution and does not contact the server. $${NAME} gives the literal text
> ${NAME}. The server gets the branch name as a parameter, so requests for
> different branches do not mix their branch names.
> 
> A variable with no value and no default, a value or a default with a line
> break, and a -e variable that no file uses are errors in the CLI. The three
> config commands take files only: they refuse a directory and a Builder file,
> and config apply also takes its files as arguments. The API error text
> "invalid workflow name" is now "invalid branch name", and
> store.NewConfigFromFile and config.CreateFromPath are removed.
> 
> Closes sandialabs/sceptre-phenix#461

> add variables from flags and env files

[**breaking**]: caffeinated phenix [_(15519107)_](https://github.com/sandialabs/sceptre-phenix/commit/155191074c4eff154fc2176a28a50befbe8629a0) ([PR 447](https://github.com/sandialabs/sceptre-phenix/pull/447))

> Make the web UI fast and keep minimega from becoming the bottleneck: pages show cached data at once and refresh in the background, VM listing takes a fixed number of minimega commands, and screenshots are taken only for VMs someone is viewing. Add State of Health, WebShark with live capture streaming, nested and outside disk images, disk backing chain and qcow checks before a start, VM annotation editing, a persistent minimega console, jobs with feedback, audit events, health endpoints, graceful shutdown, JSON errors with stable codes, `phenix doctor` with a redacted `--report`, CLI commands for disks, experiment files, logs, users and runtime settings with `-o` output formats and `--dry-run`, the experiment name in State of Health logs, a generated CLI reference, and CI checks for contracts, performance budgets, vulnerabilities and SBOMs, along with security and bug fixes.
> 
> Also add experiment packet captures, a new VNC console with VM tools, live tiles and a split view in place of the vendored noVNC page, the steps and the step times of an experiment start, stop and delete, a pool of read-only minimega connections, schedule warnings, pinned VLANs and ID ranges on the VLANs page, and confirmation of VM actions in the web UI.

> caffeinated phenix

### 🚀 Features

- _(api)_ accept variables in workflow requests [_(7ed8b1aa)_](https://github.com/sandialabs/sceptre-phenix/commit/7ed8b1aad219bc9d6d332c216fc345ca030cb430) ([PR 576](https://github.com/sandialabs/sceptre-phenix/pull/576))

- Adding explicit launchability semantics for topology nodes [_(714c30fc)_](https://github.com/sandialabs/sceptre-phenix/commit/714c30fc8997093b7561f9620e62c17b6620df21) ([PR 589](https://github.com/sandialabs/sceptre-phenix/pull/589))

- _(startup)_ support phenix/startup-set-hostname annotation [_(64dad8d9)_](https://github.com/sandialabs/sceptre-phenix/commit/64dad8d90dc70795dbf7f7abd1b80888cfd25e9b) ([PR 581](https://github.com/sandialabs/sceptre-phenix/pull/581))

### 🐛 Bug Fixes

- _(tmpl)_ stop defaulting Linux VMs to the qxl video card [_(74416e46)_](https://github.com/sandialabs/sceptre-phenix/commit/74416e46aeba0b52c574079d3466f84c1eec94c5) ([PR 602](https://github.com/sandialabs/sceptre-phenix/pull/602))

- _(web)_ send every held start progress, end the notes goroutine with its start [_(b1b8bee8)_](https://github.com/sandialabs/sceptre-phenix/commit/b1b8bee8c805062f5633416fe45348b86df2a0a4) ([PR 612](https://github.com/sandialabs/sceptre-phenix/pull/612))

- _(experiment)_ guard the namespace clear on delete [_(b2a594a3)_](https://github.com/sandialabs/sceptre-phenix/commit/b2a594a3b21533dcfbcfc2e827b0ec4e0287fe10) ([PR 610](https://github.com/sandialabs/sceptre-phenix/pull/610))

- _(experiment)_ clear the minimega namespace when deleting an experiment [_(211fbd16)_](https://github.com/sandialabs/sceptre-phenix/commit/211fbd162d44ec28431e8677e659df8defc09044) ([PR 610](https://github.com/sandialabs/sceptre-phenix/pull/610))

- _(soh)_ tolerate PowerShell progress output in Windows listener checks [_(0f8f8cac)_](https://github.com/sandialabs/sceptre-phenix/commit/0f8f8cacfa8e049bd562e431a667c5966822378a) ([PR 595](https://github.com/sandialabs/sceptre-phenix/pull/595))

- _(plog)_ append to a new log file so other phenix processes' lines survive [_(8e3bfbe8)_](https://github.com/sandialabs/sceptre-phenix/commit/8e3bfbe860dba3bfd95e545aca50591cc41343ca) ([PR 600](https://github.com/sandialabs/sceptre-phenix/pull/600))

- _(cli)_ remove the response body from the debug log [_(e9e61dae)_](https://github.com/sandialabs/sceptre-phenix/commit/e9e61daefedf5f1566ce9889a559eccb3d95d5c5) ([PR 597](https://github.com/sandialabs/sceptre-phenix/pull/597))

- _(inject)_ match Windows inject paths regardless of case [_(e9202a64)_](https://github.com/sandialabs/sceptre-phenix/commit/e9202a64a4d3600738fb68d1d920406ca4c58387) ([PR 570](https://github.com/sandialabs/sceptre-phenix/pull/570))

- _(topology)_ require external nodes to be explicitly true [_(8e093eb5)_](https://github.com/sandialabs/sceptre-phenix/commit/8e093eb5ab68e5f4d0ff83e25fd8709beef8cb59) ([PR 590](https://github.com/sandialabs/sceptre-phenix/pull/590))

- _(image)_ restore nested template assets into new directories [_(4847da55)_](https://github.com/sandialabs/sceptre-phenix/commit/4847da55706d2a5823ddb8d01713d70d3d0aeccc) ([PR 569](https://github.com/sandialabs/sceptre-phenix/pull/569))

- _(startup)_ stop adding the auto-logon user to Administrators [_(1367f8bd)_](https://github.com/sandialabs/sceptre-phenix/commit/1367f8bd1a95d343aaaf6e40009326419b66a2ba) ([PR 568](https://github.com/sandialabs/sceptre-phenix/pull/568))

- _(startup)_ run the Windows startup task once per boot [_(b3839fa5)_](https://github.com/sandialabs/sceptre-phenix/commit/b3839fa519aceaab10c0fedc21440c336e662792) ([PR 567](https://github.com/sandialabs/sceptre-phenix/pull/567))

- _(soh)_ send Windows listener checks as an encoded command [_(4cc10986)_](https://github.com/sandialabs/sceptre-phenix/commit/4cc1098633489b44fce756532822a6688436d7ea) ([PR 584](https://github.com/sandialabs/sceptre-phenix/pull/584))

- _(vm)_ apply deletions when redeploying with replicated injects [_(a42fb98d)_](https://github.com/sandialabs/sceptre-phenix/commit/a42fb98d08a5afb386f407b72d6e255f419bc23d) ([PR 585](https://github.com/sandialabs/sceptre-phenix/pull/585))

### 📚 Documentation

- document caffeinated phenix and refactor docs [_(86fd7323)_](https://github.com/sandialabs/sceptre-phenix/commit/86fd73236988c7a1f40d672eedb5db2cd42904ad) ([PR 553](https://github.com/sandialabs/sceptre-phenix/pull/553))

### 🧪 Testing

- _(cmd)_ count the start marker update when a forced delete runs [_(1ef35056)_](https://github.com/sandialabs/sceptre-phenix/commit/1ef35056c440a984971fa343e0c72d83ea09d791) ([PR 610](https://github.com/sandialabs/sceptre-phenix/pull/610))

### 🧹 Chore

- _(ci)_ lock workflow actions with actions.lock [_(41a56eb7)_](https://github.com/sandialabs/sceptre-phenix/commit/41a56eb79b675729465d5b26849be437a33694ad) ([PR 615](https://github.com/sandialabs/sceptre-phenix/pull/615))

- _(ci)_ add releasaurus to automate releases and changelog [_(d19dfdb9)_](https://github.com/sandialabs/sceptre-phenix/commit/d19dfdb9bacd82aeac221666e08da05dd8b2dc55) ([PR 601](https://github.com/sandialabs/sceptre-phenix/pull/601))

- _(deps)_ bump the npm group deps which are safe [_(f7528604)_](https://github.com/sandialabs/sceptre-phenix/commit/f7528604f8c573d387bfa65100b508c9abaabc58) ([PR 586](https://github.com/sandialabs/sceptre-phenix/pull/586))

- _(deps)_ bump the pip group in /docs with 2 updates [_(58a6ac31)_](https://github.com/sandialabs/sceptre-phenix/commit/58a6ac31147e5216f8f4bd20d952d1f75f8f14db) ([PR 573](https://github.com/sandialabs/sceptre-phenix/pull/573))

## Before automated releases

Release notes above this section are generated from the Conventional Commit
subjects on `main` when each release is made. The notes below were written by
hand before releases were automated.

## [2026.11.12] - 2026-11-12

### Fixed

- **Startup App DNS**: On Linux VMs running `systemd-resolved`, the startup app sets the topology's DNS servers in `/etc/systemd/resolved.conf.d/phenix.conf` instead of appending them to `/etc/resolv.conf`, which `systemd-resolved` rewrites when interfaces change.

## [2026.11.04] - 2026-11-04

### Added

- **Web UI Help**: Added a Help link to the documentation in the footer.
- **Image Releases**: `phenix image create` recognizes the Debian releases `trixie` and `forky`.
- **SCORCH**: Support the `cleanup` stage in the built-in `tap` component for reliable tap teardown on run completion or cancellation.
- **Workflow CLI**:
  - Added `phenix workflow apply <DIR|NAME>`, which deploys a topology directory (`phenix-configs/`, `phenix-injects/` and `phenix.yml`) in one command. `-n, --dry-run` validates everything and changes nothing, and `-f, --force` allows restarting a running experiment. ([#445](https://github.com/sandialabs/sceptre-phenix/pull/445))
  - Added `--follow-inject-symlinks` to `phenix workflow apply` to follow symbolic links in `phenix-injects/` and copy targets as regular files and directories (`cp -aL` behavior).
- **Settings**: Added `base-dir.injects` and `base-dir.topologies`, the directories `phenix workflow apply` stages injects in and looks up topology directories in. ([#445](https://github.com/sandialabs/sceptre-phenix/pull/445))
- **Workflow API**: The workflow endpoints accept `?dryRun=true`, which validates the request and changes nothing, and return a JSON result. ([#445](https://github.com/sandialabs/sceptre-phenix/pull/445))
- **Validation Errors**: Config validation errors from the CLI, the API and the web UI name the list item, its hostname or name, and the line. ([#445](https://github.com/sandialabs/sceptre-phenix/pull/445))
- **CLI**: `phenix vlan alias <experiment> <alias>` now prints the VLAN ID of that alias, or an error if the experiment has no such alias or the alias has no VLAN ID yet, instead of rejecting the arguments. Its shell completion also completes experiment and alias names.
- **CLI**: Added `phenix minimega` as an alias for `phenix mm`, and `-a` and `-n` as shorthands for `--attach` and `--namespace`.
- **CLI**: Added tab completion for `phenix mm`, which will now suggest minimega commands from the running minimega and `--namespace` from the names of running experiments.

### Changed

- **Web UI Accessibility**: The web UI now meets more WCAG 2.2 AAA criteria, with 7:1 text contrast, headings, item names in page titles, keyboard access to all controls, and less motion when the user asks for it. The browser tests now also fail on axe-core AAA violations and scan pages that show data.
- **Image Defaults (breaking)**: `phenix image create` defaults `--release` to `noble`. Debian releases now default to the Debian components `main contrib non-free non-free-firmware` instead of the Ubuntu ones.
- **Image miniccc Service**: `miniccc` systemd service created by `phenix image {build|inject-miniexe}` now sets `User=root` and `HOME=/root`, so commands run through `cc exec` have an environment.
- **Workflow API**: A workflow apply is validated before a running experiment is stopped, so an invalid one returns 400 or 409 instead of 500 and leaves the experiment running. ([#445](https://github.com/sandialabs/sceptre-phenix/pull/445))
- **Workflow configs**: `POST /api/v1/workflow/configs/{branch}` refuses a config whose kind or name uses a placeholder other than `${BRANCH_NAME}`. ([#436](https://github.com/sandialabs/sceptre-phenix/pull/436))
- **Workflow Schema (breaking)**: Workflow configs are validated against the new `Workflow` schema, so unknown or misspelled keys, values of the wrong type and a missing `spec` return 400 instead of being ignored. ([#445](https://github.com/sandialabs/sceptre-phenix/pull/445))
- **CLI**: `phenix mm` now stops parsing its own flags at the first minimega argument, so flags meant for minimega (for example the `-a` in `phenix mm cc exec ls -a`) are passed through. `phenix mm` and global flags must now come *before* the minimega command.
- **CLI**: Upgraded cobra from v1.0.0 to v1.10.2 and pflag from v1.0.3 to v1.0.9. `phenix completion bash` now generates cobra's V2 Bash script, and `phenix completion powershell` includes descriptions.

### Removed

- **Topology v0 (breaking)**: Topology configs with apiVersion `phenix.sandia.gov/v0` are no longer supported.
- **Scenario v1 (breaking)**: Scenario configs with apiVersion `phenix.sandia.gov/v1` are no longer supported.
- **Config CLI and API (breaking)**: Removed the `--show-upgraded` (`-u`) flag of `phenix config get` and the `noupgrade` query parameter of `GET /api/v1/configs/{kind}/{name}`.

### Fixed

- **Web UI Accessibility**: Fixed WCAG A and AA failures that only showed with data: controls that worked only with a mouse, controls with no name, low-contrast colored buttons and tags, dialogs without a dialog role or focus return, and a keyboard trap in the terminal.
- **Web UI Idle Timeout**: A warning time longer than the idle timeout no longer delays the logout past the timeout, and Settings rejects a warning time that is not shorter than the timeout.
- **Web UI**: The multi-VM toolbar of a running experiment no longer shows two Restart buttons.
- **CLI**: `phenix mm` exited 0 even when minimega reported an error or the connection to minimega was lost. It now logs the error, prints it to stderr, and exits non-zero.
- **CLI**: `phenix mm` sent empty arguments and arguments containing `#`, quotes, or backslashes to minimega unquoted, so minimega dropped or misread them. Combining `--namespace` with a whole command passed as one string, such as `phenix mm -n my-exp "vm info"`, also failed.
- **CLI**: Zsh and PowerShell shell completion only completed command and flag names, never values such as experiment, VM, or config names, because the scripts generated by cobra v1.0.0 were static. They now complete the same values as Bash and Fish.
- **Web UI**: The Configs page shows validation errors for uploaded configs again instead of failing silently. ([#445](https://github.com/sandialabs/sceptre-phenix/pull/445))
- **Workflow API**: `POST /api/v1/workflow/configs/{branch}` returns 400 for a config with a missing or unknown kind, or with `/` in its name, instead of dropping the connection. ([#445](https://github.com/sandialabs/sceptre-phenix/pull/445))
- **CLI**: Every `phenix` command waits at most one minute for the server's options over `--unix-socket` instead of hanging on a server that never answers. ([#445](https://github.com/sandialabs/sceptre-phenix/pull/445))
- **Startup App**: Switch C2 startup script execution (`phenix/startup-via-cc`) from `cc exec-once` to `cc exec` so commands are delivered when the `miniccc` client connects and re-run on VM reboots.

### Security

- **API Authentication**: The auth middleware let any request whose path ended in `/login` or `/signup` through without a token, which included routes such as `/api/v1/experiments/{name}` and `/api/v1/configs/{kind}/{name}` when the last path variable was `login`. Only `/api/v1/login`, `/api/v1/signup`, and the file server `/login` are now public. Signing in with an unknown username now returns the same 401 as a wrong password, after the same bcrypt work, instead of a 404 that echoed the username. With proxy authentication the 404 still carries the proxied username, which the web UI uses to start sign-up.
- **Workflow configs**: `POST /api/v1/workflow/configs/{branch}` no longer exposes server environment variables in its errors to callers who may not write that config, and checks the role's config names when creating one. ([#436](https://github.com/sandialabs/sceptre-phenix/pull/436))

## [2026.10.02] - 2026-10-02

### Added

- **Topology Builder**:
  - **Topology Endpoints**: Added `POST /api/v1/builder/topologies` and `PUT /api/v1/builder/topologies/{name}` to create and save a topology and its diagram without touching an experiment; both refuse the write while an experiment built from that topology is running.
  - **Default Disk Images**: Added the `$DEFAULT_VM_IMAGE` and `$DEFAULT_ROUTER_IMAGE` experiment variables, which set the disk image new VM and router nodes are created with.
  - **API Documentation**: Documented the Builder routes in `openapi.yml`, which previously carried none of them.
- **Documentation Sources**: Consolidate the phēnix MkDocs site into this repository so documentation changes can ship with the code they describe.
- **Tunneler Web Interface**: Add a local web dashboard for listing, enabling, disabling, and moving listeners, with live WebSocket updates.
- **Experiment Lifecycle Triggers**: Added `phenix exp trigger` for manually invoking app lifecycle stages. Deprecated `phenix exp trigger-running`; use `phenix exp trigger running` instead. The command errors out if a given app isn't part of the experiment or if the requested lifecycle stage isn't applicable to it, and shell completion only suggests apps applicable to the given experiment and stage.

### Changed

- **Web UI Accessibility**: Declared the page language, added accessible names to icon-only buttons, links, and form controls, labelled the config selection checkboxes, made the log viewer keyboard-scrollable, added a visible keyboard focus indicator, a skip link, per-route page titles, and pagination control names, fixed low-contrast placeholder, danger, and code colours, made the Settings form submit on Enter, and added an axe-core WCAG 2.2 AA scan of every route to the browser smoke tests.
- **CLI / Web UI**: Display the release version or source branch alongside the commit hash and build timestamp in the version output and footer.
- **Topology Builder**:
  - **mxGraph**: Updated the vendored mxGraph from 4.1.0 to 4.2.2, the final release before the project was archived. Upstream changed the modifier that deletes a cell together with its connected edges from Shift to Ctrl.
  - **Editor**: The sidebar node palettes now open expanded, the export dialog offers only the XML and SVG formats the server can produce, and the Help button opens the phēnix documentation instead of the defunct `minimega.org`.
- **Topology validation**: Reject the node hostnames `all`, all-digit names, and `phenix` on Windows nodes, and warn about hostnames that may cause problems.
- **Topology schema**: Require node hostnames to be at least 2 characters long.
- Removed the unsupported `Printer` and `Server` topology node types.

### Fixed

- **Topology Builder**:
  - **Annotation Loss**: Saving a topology replaced the config's entire metadata annotation map, discarding every annotation other than `builder-xml`.
  - **Crash on Invalid Input**: A schema-invalid topology crashed the handlers with a nil-pointer dereference instead of returning a validation error.
  - **VLAN Aliases**: Updating an experiment replaced its whole alias map, discarding the IDs phēnix had allocated automatically; aliases are now rebuilt from the saved topology.
  - **Missing Node Icons**: Diagrams lost the stencil directory on every `image=` style, so nodes rendered as missing images. All three import paths, including Edit Diagram, now restore it.
  - **Node Types**: Importing JSON overwrote each node's phēnix `type` with `kvm` or `container`; icon selection now reads `general.vm_type` and `type` keeps a schema-valid role.
  - **Downloads**: `POST /builder/save` served percent-encoded text as `text/plain` with a malformed attachment filename, and accepted empty or unsupported requests.
  - **Authorization**: Using a scenario now requires update permission on it, creating a topology authorizes the named topology rather than the `configs` resource as a whole, and requests missing a name, topology, or diagram are rejected before the data store is touched.
  - **Scenario Membership**: Adding a topology to a scenario now matches names exactly rather than by substring, and no longer creates duplicate or empty entries.
  - **Clipped Dialogs and Panels**: Dialog buttons rendered outside their dialogs, dialog content rendered underneath pinned button rows, and the format panel cut off its buttons, option rows and tab title. The About dialog also drew a redundant corner close image next to its own Close button.
- **Web UI**: The log viewer no longer leaves blank gaps between entries when several log messages share the same millisecond timestamp.
- **Web UI RBAC**: Match resource names with the same namespace-aware semantics as the server, so the UI no longer shows controls the server would reject.
  - A bare pattern such as `vm1` or `*` no longer matches namespaced VM names such as `exp1/vm1`; use `exp1/*` or `*/vm1`.
  - Globstars, braces, and extglobs in patterns no longer match names that the server denies.
  - Config permissions are checked against `<Kind>/<name>`, as the server does.
  - VM snapshot controls check `vms/snapshots` with the server's verbs: `create` to take a snapshot and `update` to restore one. Roles such as Experiment User now see the snapshot button.
- **vrouter**: Set VyOS and Vyatta router hostnames exactly as written in the topology instead of lowercasing them and replacing `.` and `_` with `-`, so the guest hostname matches the minimega VM name. Firewall nodes already behaved this way.
- **Tunneler**:
  - **Listener State Synchronization**: Centralized local listener tracking behind a synchronized manager to prevent concurrent map and state access.
  - **Operation Reporting**: Return errors for unknown listeners and local port conflicts instead of reporting successful operations.
  - **Argument Handling**: Reject malformed command arguments and Unix socket payloads without panicking.
  - **Listener Moves**: Restore an active listener's original port when moving to a new port fails.
  - **Listener IDs**: Maintain a direct ID index and prevent IDs from being reused during a tunneler session.
  - **Listener Listing**: Return local listeners in deterministic ID order.
  - **Duplicate Listeners**: Treat repeated listener creation events as idempotent without replacing active listeners.
  - **Unix Socket Protocol**: Replace Gob messages with JSON and typed listener action payloads.
- **Web UI VM Interfaces**: Preserve the experiment's configured bridge when reconnecting a disconnected VM interface.
- **Web UI**: Removed non-functional packet-capture controls from the IP column header and renamed the IPv4 column to IP.
- **Web UI VNC Tab**: Excluded external/HIL nodes and "Do Not Boot" (DNB) nodes from the VNC tab in the running experiment view.
- **VM Snapshots**: Replaced deprecated minimega `vm migrate` commands with `vm save` and `vm config state` for snapshot, restore, and redeploy workflows.
- **Image Script Updates**: Prevented `phenix image update` from duplicating refreshed scripts in `script_order`.

## [2026.08.26] - 2026-08-26

### Added

- **CLI Command Aliases**: Added `exp del`, `exp trig`, `exp res`, `exp rec`, `image del`, `config del`, and `vm res`.

## [2026.08.25] - 2026-08-25

### Added

- **Web UI (Vue 3)**: Upgraded the web frontend to Vue 3 (Vuex → Pinia, vue-resource → axios, vue-cli → Vite, Buefy 1.0). Page components now load dynamically for a quicker initial load, and the codebase was reorganized (page components moved to `views/`).
- **Idle Timeout / Auto-Logout**: Added a configurable inactivity timeout that warns and then logs the user out. Managed from the web UI **Settings** page and backed by a new `GET /api/v1/settings/timeout` route.
- **Podman CI**: Added a GitHub Actions job that builds the Podman `Containerfile` (through the Go build stage) so the Podman build path can't break unnoticed.

### Changed

- **Web UI Build**: Replaced yarn with npm and `vue-cli` with Vite; the UI build toolchain now targets Node 24.
- **Web UI Environment Variables**: Build-time UI environment variables are now prefixed `VITE_` instead of `VUE_APP_` (e.g. `VITE_AUTH` replaces `VUE_APP_AUTH`, and `VITE_BASE_PATH` replaces `VUE_BASE_PATH`). The Docker `PHENIX_WEB_AUTH` / `PHENIX_BASE_PATH` build args are unchanged.

## [2026.04.17] - 2026-04-17 (1.0.0)

### Added

- **Centralized Logging Architecture**: Implemented a unified logging system where phēnix core aggregates logs from internal services and external apps.
- **Dynamic Configuration**: Integrated `viper` with `fsnotify` to allow hot-swapping of configuration settings (e.g., log levels) without restarting services.
- **Log Rotation**: Configurable log rotation settings (`max-size`, `max-backups`, `max-age`) for the persistent system log.
- **Example Applications**:
  - **Documentation**: Consolidated all example documentation into a single `examples/README.md`. Added sections on the "App Contract", developer usage, and common pitfalls.
  - **CI Integration**: Added a new GitHub Actions workflow (`.github/workflows/examples.yml`) and Makefile targets (`make examples`) to automatically build and test the examples.
  - **Python Example**:
    - Includes panic simulation logic to demonstrate structured error logging.
    - Added comprehensive unit tests (`test_app.py`) covering configuration, modification, and crash recovery.
  - **Go Example**:
    - Uses core `phenix/types` and `phenix/store` packages for robust configuration parsing.
    - Includes panic recovery middleware to log stack traces as structured JSON.
    - Supports dynamic log levels via `PHENIX_LOG_LEVEL`.
    - Added unit tests (`main_test.go`) using the subprocess pattern to verify CLI behavior, panic recovery, and log output.
- **Documentation**:
  - Comprehensive `README.md` updates including architecture diagrams, configuration tables, and developer guides.
  - Added dependency installation instructions (Go, Python, Node, Protoc) for local development.
  - Added developer guidelines for Python app error handling (raise vs sys.exit).
- **Build Tools**: Added `make docker` target for easier container builds.
- **Build System**: Standardized Makefiles with consistent targets (`help`, `all`, `test`, `lint`, `format`, `clean`) and improved help output.
- **Code Quality**: Integrated `golangci-lint` with a comprehensive ruleset (`.golangci.yml`) and fixed numerous static analysis issues. (Note: Some linters are currently disabled to facilitate incremental adoption).
- **Shell Completion**: Added `phenix completion` command for Bash, Zsh, Fish, and PowerShell.
- **Docker Wrapper**: Added `make install-wrapper` to support shell completion when running via Docker.

### Changed

- **Log Output**: Default log output format changed to structured JSON on `stderr` for applications.
- **Configuration Management**: Moved from static flags/env vars to a watched `config.yaml` file managed via `phenix settings` commands.
- **CLI Commands**: Separated runtime configuration (`phenix settings`) from persistent database management (`phenix settings db`). Replaced `reset` command with `unset --all`.
- **CLI UX**: Added helpful error message when `phenix settings unset` is called without arguments.
- **Configuration Precedence**: Enforced `Flag > File > Env > Default` precedence for runtime settings. This ensures `phenix settings set` commands correctly override Docker environment variables.
- **Hot-Swapping**: Enabled runtime configuration updates for `log.console` and `ui.logs.level` without requiring a service restart.
- **Dependencies**: Updated Go modules to version 1.24 to leverage loop variable safety fixes and `slog` support.
- **Refactor**: Removed legacy/redundant `ui.log-level`, `ui.log-verbose`, and `ui.logs.phenix-path` configuration settings.
- **Refactor**: Renamed `log.output` to `log.console` and `log.file.*` to `log.system.*` to clarify their purpose (Human vs Machine).
- **Refactor**: Removed deprecated `ui.unix-socket-endpoint` and `ui.minimega-path` flags.
- **Refactor**: Removed noisy debug logs from HTTP handlers to improve log clarity. Use the `--log-requests` flag with the `ui` command to see HTTP traffic logs instead.
- **Refactor**: Updated `vrouter` app to use structured logging instead of `fmt.Printf`.
- **Refactor**: Replaced `go-bindata` with Go 1.16+ `embed` package for asset embedding, removing the build dependency on `go-bindata`.
- **Performance**: Removed excessive debug logging from hot paths in log file cache management to reduce I/O overhead during high-frequency UI polling.

### Removed

- **Legacy Tests**: Removed outdated `testing/` directory and unused `*_test.go` files (replaced by `examples/`).

### Fixed

- **Timestamp Consistency**: Enforced `2006-01-02 15:04:05.000` time format across file logs.
