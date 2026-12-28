# Changelog

## [1.1.3](https://github.com/swade1987/agenc/compare/v1.1.2...v1.1.3) (2026-12-28)


### Bug Fixes

* clear the small faults left over from the start-up fix ([#169](https://github.com/swade1987/agenc/issues/169)) ([1231cad](https://github.com/swade1987/agenc/commit/1231cad308c82c675752d64b9cf9d36222dba337))
* **prime:** shorten the startup briefing so Claude Code loads all of it ([#167](https://github.com/swade1987/agenc/issues/167)) ([a99f0f9](https://github.com/swade1987/agenc/commit/a99f0f91b30f6f374fdfceff67f951355fe96d5e))
* **server:** bring in another machine's config commits before pushing ([#163](https://github.com/swade1987/agenc/issues/163)) ([c2f17f2](https://github.com/swade1987/agenc/commit/c2f17f2330c7f71820ae81c9a7f66987fbf649e8))
* **server:** notify when the config fetch or push keeps failing ([#165](https://github.com/swade1987/agenc/issues/165)) ([9635964](https://github.com/swade1987/agenc/commit/963596428040af24cffa7f5efc3c34da47c7e735))
* **server:** notify when the config stops syncing and keep out one it cannot read ([#164](https://github.com/swade1987/agenc/issues/164)) ([989d2af](https://github.com/swade1987/agenc/commit/989d2afafd58cfa17b01b04a156b03575ed54ed3))
* **server:** retry a failed config push and end a hung session summary ([#162](https://github.com/swade1987/agenc/issues/162)) ([d59e6bd](https://github.com/swade1987/agenc/commit/d59e6bd8126e8f7536c182977d3d36b51e57b13a))
* **server:** start on the first command in a new directory and say why a start fails ([#168](https://github.com/swade1987/agenc/issues/168)) ([4db68e1](https://github.com/swade1987/agenc/commit/4db68e1c69e792dcc844c901e39728fbe223cc6a))
* **tmux:** name the exact session in every session lookup ([#157](https://github.com/swade1987/agenc/issues/157)) ([6fc0935](https://github.com/swade1987/agenc/commit/6fc09352972f6172931cbb1bb5e10dc920a8488f))

## [1.1.2](https://github.com/swade1987/agenc/compare/v1.1.1...v1.1.2) (2026-12-23)


### Bug Fixes

* **detach:** say when the terminal could not be asked what is shown ([#155](https://github.com/swade1987/agenc/issues/155)) ([e70f853](https://github.com/swade1987/agenc/commit/e70f853bb120f822d50d504efe9705a414b94443))
* **hooks:** turn the git hooks on when Claude starts in a fresh clone ([#151](https://github.com/swade1987/agenc/issues/151)) ([fd335e6](https://github.com/swade1987/agenc/commit/fd335e6e508fcd61cfa32457d92483bec7a2b36d))
* **rex:** let a server started from a Rex tab see every session ([#154](https://github.com/swade1987/agenc/issues/154)) ([699eefa](https://github.com/swade1987/agenc/commit/699eefaa6c16ec5714d363384217d5f700ebf48c))
* **server:** keep refreshing a repo when a tag has moved upstream ([#153](https://github.com/swade1987/agenc/issues/153)) ([104b2b4](https://github.com/swade1987/agenc/commit/104b2b49cd89a3df995c1068c26d5ce83303f375))

## 1.1.1 (2026-12-23)


### Bug Fixes

* **rex:** go to a tab on another Mac by its position ([#148](https://github.com/swade1987/agenc/issues/148)) ([df13763](https://github.com/swade1987/agenc/commit/df13763980819f0eb12135e02fb5b04c84be6388))
* **server:** report a detach that could not ask the terminal ([#149](https://github.com/swade1987/agenc/issues/149)) ([803a731](https://github.com/swade1987/agenc/commit/803a731a64631ac248be33eca39b15f60115f598))

## 1.1.0 (2026-12-22)


### Features

* **server:** notice a scheduled cron firing that never launched ([#130](https://github.com/swade1987/agenc/issues/130)) ([b46c18f](https://github.com/swade1987/agenc/commit/b46c18f728e925064445c34d2fae632eecbca53d))


### Bug Fixes

* **launchd:** report a cron load or unload that launchd refuses ([#134](https://github.com/swade1987/agenc/issues/134)) ([496c4c8](https://github.com/swade1987/agenc/commit/496c4c8330af40f9c19a496deb9554d39a170370))
* **rex:** find the pool session by its ID so a rename keeps it ([#132](https://github.com/swade1987/agenc/issues/132)) ([3305dd0](https://github.com/swade1987/agenc/commit/3305dd02963f3d531d01c5d42d62556afd65d6c3))
* **rex:** switch to the mission's tab from a second Mac ([#143](https://github.com/swade1987/agenc/issues/143)) ([f488a64](https://github.com/swade1987/agenc/commit/f488a641d6b0338ab09c7236993915089a25fce4))
* **server:** end hung git commands in the library refresh and config auto-commit ([#138](https://github.com/swade1987/agenc/issues/138)) ([ea283cf](https://github.com/swade1987/agenc/commit/ea283cf93cc2f5ba6bd732f973fef32cac77e79b))
* **server:** keep a hung git command from stopping other writeable copies ([#137](https://github.com/swade1987/agenc/issues/137)) ([f626434](https://github.com/swade1987/agenc/commit/f626434d19691b1677de353319c9ef03fe62dd10))
* **server:** report a writeable copy whose fetch or sync loop has stopped ([#136](https://github.com/swade1987/agenc/issues/136)) ([12eadd2](https://github.com/swade1987/agenc/commit/12eadd24f608bcb50bd9129ae215e7ffb87967ef))
* **server:** report writeable-copy work that is not committed ([#135](https://github.com/swade1987/agenc/issues/135)) ([05a5deb](https://github.com/swade1987/agenc/commit/05a5debbe3f862874bab7a40b4195e4cc53a19d1))
* **server:** say why detach does nothing in the pool session ([#144](https://github.com/swade1987/agenc/issues/144)) ([f0a53b0](https://github.com/swade1987/agenc/commit/f0a53b04593a52ae23502362f301b79f2f12f59e))
* **server:** wait for a removed cron job to go before loading its new plist ([#133](https://github.com/swade1987/agenc/issues/133)) ([d21af52](https://github.com/swade1987/agenc/commit/d21af5209e9912b3ac9d25aeae90b74fc3812584))

## 1.0.1 (2026-12-21)


### Bug Fixes

* **rex:** run AgenC keys from a second Mac on the session's own host ([#128](https://github.com/swade1987/agenc/issues/128)) ([610a317](https://github.com/swade1987/agenc/commit/610a317b44ee6bebe5671525133cf666b676daa8))
* **server:** never idle-stop a mission a person started ([#125](https://github.com/swade1987/agenc/issues/125)) ([42f9150](https://github.com/swade1987/agenc/commit/42f915045dabe7b62c570161826d2e230aef435e))

## 1.0.0 (2026-12-18)


### Bug Fixes

* **stash:** refuse a stash ID that would leave the stash directory ([#117](https://github.com/swade1987/agenc/issues/117)) ([46e0911](https://github.com/swade1987/agenc/commit/46e0911327987d1e736b498832141d859e941627))


### Documentation

* put the Release-As footer in the squash message ([#121](https://github.com/swade1987/agenc/issues/121)) ([73e0096](https://github.com/swade1987/agenc/commit/73e0096439415c67824715a62cc8ee3137257146))

## 0.19.1 (2026-12-18)


### Bug Fixes

* **rex:** give the mission name the whole first line in the mission picker ([#105](https://github.com/swade1987/agenc/issues/105)) ([acd00ab](https://github.com/swade1987/agenc/commit/acd00ab6693aa4eed07f187d6df7695259aa80c3))
* **shellpath:** find the PATH marker after escape sequences rc files print ([#102](https://github.com/swade1987/agenc/issues/102)) ([1634818](https://github.com/swade1987/agenc/commit/16348187cf1c22722348b2c8d9ec3c86517b3719))

## 0.19.0 (2026-12-18)


### Features

* **rex:** switch to the mission's tab after Attach Mission ([#98](https://github.com/swade1987/agenc/issues/98)) ([1ee6cbb](https://github.com/swade1987/agenc/commit/1ee6cbb0e8ab582b2aaf677612583184b3c07af2))
* **server:** take the daemon's PATH from the user's shell ([#88](https://github.com/swade1987/agenc/issues/88)) ([9b8f0bf](https://github.com/swade1987/agenc/commit/9b8f0bfbbd68ada5e27625b23528a8d8c984fdf7))


### Bug Fixes

* **build:** format-check with the pinned toolchain's gofmt ([#95](https://github.com/swade1987/agenc/issues/95)) ([c01510f](https://github.com/swade1987/agenc/commit/c01510fabca6ad012c1b8c21ad5e4140c3f47170))
* **claude:** resolve the claude binary reliably and fail loudly when it is missing ([#99](https://github.com/swade1987/agenc/issues/99)) ([023b79b](https://github.com/swade1987/agenc/commit/023b79b76d77bef49fc1432d6abdb9fb0fae8c3f))
* **cron:** validate the repo before it becomes a command argument ([#100](https://github.com/swade1987/agenc/issues/100)) ([baf0c25](https://github.com/swade1987/agenc/commit/baf0c25ae6c4892d0f8ff15d854a8c0edc227186))
* **repo:** clone repos atomically and stop a clone when its caller gives up ([#96](https://github.com/swade1987/agenc/issues/96)) ([b2f2d20](https://github.com/swade1987/agenc/commit/b2f2d2039f8c8d7271e497847faa8e195a4357dc))
* **rex:** switch to a new mission's tab after the palette creates it ([#91](https://github.com/swade1987/agenc/issues/91)) ([4a946c9](https://github.com/swade1987/agenc/commit/4a946c9c78ff21b55ae5163db4e3cdb21374deff))

## 0.18.0 (2026-12-15)


### ⚠ BREAKING CHANGES

* **cli:** read send-keys stdin only with no keys or at - ([#84](https://github.com/swade1987/agenc/issues/84))

### Features

* **rex:** have agenc rex inject list the keys it takes over ([#70](https://github.com/swade1987/agenc/issues/70)) ([be73deb](https://github.com/swade1987/agenc/commit/be73deb8d97d9efa097a89600c81308baec5b989))
* **rex:** label the mission's Claude block ([#85](https://github.com/swade1987/agenc/issues/85)) ([b00c93d](https://github.com/swade1987/agenc/commit/b00c93d1ea3181a01628fbbdf1a6d06f795f848d))


### Bug Fixes

* **cli:** act on every mission ID given to mission stop, archive and rm ([#82](https://github.com/swade1987/agenc/issues/82)) ([7b5fe80](https://github.com/swade1987/agenc/commit/7b5fe80fbe38f8ea94bfa00823cd5bef2c032e1c))
* **cli:** let setup be skipped with AGENC_SKIP_SETUP and keep server stop from running it ([#74](https://github.com/swade1987/agenc/issues/74)) ([83d9346](https://github.com/swade1987/agenc/commit/83d93464c1550c0b19f188114e60d2f9c0ad090e))
* **cli:** read send-keys stdin only with no keys or at - ([#84](https://github.com/swade1987/agenc/issues/84)) ([573800c](https://github.com/swade1987/agenc/commit/573800c84bfb9a0e31060d8f0f29aa4ca72ca59c))
* **hooks:** let the pre-commit hook read the index git is committing ([#80](https://github.com/swade1987/agenc/issues/80)) ([4def685](https://github.com/swade1987/agenc/commit/4def685f45088a377cd038d9f311b80ea4a9b587))
* **palette:** describe builtins in words true under tmux and Rex ([#69](https://github.com/swade1987/agenc/issues/69)) ([3a028ec](https://github.com/swade1987/agenc/commit/3a028ec447d9c9a0cc692d64ef7a604387db0770))
* **rex:** bound every rex CLI call with a 30-second deadline ([#68](https://github.com/swade1987/agenc/issues/68)) ([744ca99](https://github.com/swade1987/agenc/commit/744ca99cba0b3c3c057ffe0be4bd63925a385729))
* **rex:** open the user's EDITOR in Side Draft under Rex ([#81](https://github.com/swade1987/agenc/issues/81)) ([7db1544](https://github.com/swade1987/agenc/commit/7db1544a288c7c6701cc0f28453f2c643fdb64cf))
* **rex:** raise a background palette command's early failure in Rex ([#79](https://github.com/swade1987/agenc/issues/79)) ([8457a6f](https://github.com/swade1987/agenc/commit/8457a6f9f4fc3fd2e26456bcb02ad1f6cb13375b))
* **server:** sweep only servers that hold this directory's lock on server stop ([#76](https://github.com/swade1987/agenc/issues/76)) ([7acddf7](https://github.com/swade1987/agenc/commit/7acddf709e3a28c8557f7b33600f876463f8bd2b))

## 0.17.0 (2026-12-14)


### ⚠ BREAKING CHANGES

* remove agenc discord and the Join the Discord palette entry ([#59](https://github.com/swade1987/agenc/issues/59))

### Features

* remove agenc discord and the Join the Discord palette entry ([#59](https://github.com/swade1987/agenc/issues/59)) ([84802a3](https://github.com/swade1987/agenc/commit/84802a3e719dce0752b577f27d537288747361f8))


### Bug Fixes

* **deps:** bump github.com/go-git/go-git/v5 from 5.19.1 to 5.19.2 ([#48](https://github.com/swade1987/agenc/issues/48)) ([546384d](https://github.com/swade1987/agenc/commit/546384d580b5ac7950d58d47f21a45769a0099af))
* send feedback and agenc star to the fork, not upstream ([#50](https://github.com/swade1987/agenc/issues/50)) ([5fd7b60](https://github.com/swade1987/agenc/commit/5fd7b60043eedcaa68ef868218fea20bcf85a937))

## Changelog
