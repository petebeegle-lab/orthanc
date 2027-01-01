# Changelog

## [0.8.0](https://github.com/petebeegle-lab/orthanc/compare/orthanc-v0.7.0...orthanc-v0.8.0) (2027-01-01)


### Features

* give each ticket in a split its own build tier ([0046485](https://github.com/petebeegle-lab/orthanc/commit/004648538ee57197dcaa5a341bf8e5b5a9e4c038))
* give Planning the latest Refining proposal ([caa3cea](https://github.com/petebeegle-lab/orthanc/commit/caa3ceaf31a3b6bb77a5d0bef8d422b4bdef98c3))
* keep an issue open when a build says that checks remain after the merge ([577ce9c](https://github.com/petebeegle-lab/orthanc/commit/577ce9ce6769ab3cdfa6131abfe419944cbaa4b6))
* let a build's result list the checks that remain after the merge ([324907c](https://github.com/petebeegle-lab/orthanc/commit/324907c1e98465c853bdc19fe466b74064abccd9))
* let a handled run's Job stay for five minutes ([e3cd094](https://github.com/petebeegle-lab/orthanc/commit/e3cd0943b487c16adea906c7b0d62b728a1100e7))
* let the plan choose how much model a build needs ([513d4ed](https://github.com/petebeegle-lab/orthanc/commit/513d4ed1727453e756bd73cd7a2360d359da3ff4))
* read a build tier for each ticket of a split ([34894c0](https://github.com/petebeegle-lab/orthanc/commit/34894c094fe8d0c22d714e6c3b5df9a4363d6ae7))
* tell a run how the lane's last run ended ([1ad1bf4](https://github.com/petebeegle-lab/orthanc/commit/1ad1bf4fb534efc638557fc52d24048b0505e0bc))
* tell runs their time limit and CPUs ([4e92dd8](https://github.com/petebeegle-lab/orthanc/commit/4e92dd802187fd002629317dfe4ae3980d9dcbde))


### Bug Fixes

* give a rebuild the pull request's description ([4010ca5](https://github.com/petebeegle-lab/orthanc/commit/4010ca5b45a6ccd9e5473c2ff47d1e7cfcda420e))
* keep a card's transcripts until 80 lookups in a row find no merged pull request ([5a55f8b](https://github.com/petebeegle-lab/orthanc/commit/5a55f8bb82f56e71c1e45aa888683bf9bbde7d74))
* keep a finished run's pod until its logs are collected ([934b027](https://github.com/petebeegle-lab/orthanc/commit/934b027909c509e4fe27a7d64f86415622bfde22))
* keep one refused write from holding up other work ([ddfc1cc](https://github.com/petebeegle-lab/orthanc/commit/ddfc1cc045e37c716a484cbdb73c954acd56d081))
* keep transcripts until 80 board reads in a row lack their card ([6ca8443](https://github.com/petebeegle-lab/orthanc/commit/6ca84431455918a87faf7455d28c4fe0e9df95a8))
* start the lookup count again when a card merges, reopens or leaves Done ([66345b1](https://github.com/petebeegle-lab/orthanc/commit/66345b1586d0b2f69de31999d0349520abb3e50d))
* stop a split and say why when GitHub refuses a step ([cd33822](https://github.com/petebeegle-lab/orthanc/commit/cd33822983da87248af8311d9d035667e8e09e26))
* tell builds not to commit on a piped test result ([26c4078](https://github.com/petebeegle-lab/orthanc/commit/26c4078664b76f517e922e47103b0d4dd7626aee))
* tell GraphQL refusals from errors that can pass ([2bc1012](https://github.com/petebeegle-lab/orthanc/commit/2bc1012b9de1666b24f05ca86c82407a9b21bc30))
* trust only GitHub's bot accounts as orthanc ([ff27a50](https://github.com/petebeegle-lab/orthanc/commit/ff27a504b08b1c18537a133df761cb271ea74462))

## [0.7.0](https://github.com/petebeegle-lab/orthanc/compare/orthanc-v0.6.0...orthanc-v0.7.0) (2026-12-31)


### Features

* create the issues a retro proposes when its pull request is merged ([9bf7f89](https://github.com/petebeegle-lab/orthanc/commit/9bf7f899221e080d2b4b0812df5cc3c48b52c754))
* let a retro's result hold proposals ([278faab](https://github.com/petebeegle-lab/orthanc/commit/278faabb0ea9c4041350d86ee862a12bcef745f4))
* read merged pull requests and create plain issues on GitHub ([543e60b](https://github.com/petebeegle-lab/orthanc/commit/543e60b05fbe3510d1a30b431ba5748b5e651bed))
* record how each run ended on its start comment ([a1b31ce](https://github.com/petebeegle-lab/orthanc/commit/a1b31ce11549280204745dab120f9031be8fca9a))
* report what a finished card cost across all its runs ([64310df](https://github.com/petebeegle-lab/orthanc/commit/64310df9322acd1304aa53cf74eca4f1c332b419))
* save a stopped run's uncommitted changes and push them ([c497fc5](https://github.com/petebeegle-lab/orthanc/commit/c497fc5e8dc05280a322aa1eb8c83bd1d5f17158))
* tell the issue and the pull request about unfinished work ([2a6e3bb](https://github.com/petebeegle-lab/orthanc/commit/2a6e3bbb8abc8f44c8cbd76417cdd2bafee77360))
* turn retro findings into lessons, checks and proposals ([ffd8045](https://github.com/petebeegle-lab/orthanc/commit/ffd804572bfbb407528d88bb8db3dc282b2a5c79))


### Bug Fixes

* give postOnce its marker kind back, which split problems use ([0988292](https://github.com/petebeegle-lab/orthanc/commit/098829285fc828c7239acf4e9fd16c1206425742))
* handle a finished run whose record GitHub refuses ([a3790bd](https://github.com/petebeegle-lab/orthanc/commit/a3790bdabef86101372d6c8fa3e01813c99ec7f1))
* look for prompt fixes in orthanc, and for repeats in every repository ([8ecbb4e](https://github.com/petebeegle-lab/orthanc/commit/8ecbb4e6cc124e26487e49c62579838cee359539))
* save the rest of a stopped run's changes when git can't add one path ([bb4cf89](https://github.com/petebeegle-lab/orthanc/commit/bb4cf89f38d42b213c272341a60c2930c966f3b8))
* take an issue's description for its plan only if a split lists it ([fcead36](https://github.com/petebeegle-lab/orthanc/commit/fcead362300d1679809e23ae566dba221bc9d8ab))

## [0.6.0](https://github.com/petebeegle-lab/orthanc/compare/orthanc-v0.5.0...orthanc-v0.6.0) (2026-12-27)


### Features

* add the Refining lane, the refinement result and the reads it needs ([ac30590](https://github.com/petebeegle-lab/orthanc/commit/ac305904845d688588978ab6f30e6c16df5e7daa))
* create sub-issues and board cards through the GitHub client ([690495c](https://github.com/petebeegle-lab/orthanc/commit/690495ca8024c152e11d90fcad31680641ac3c0f))
* create the tickets of a split once a person approves it ([c1971e4](https://github.com/petebeegle-lab/orthanc/commit/c1971e474eea351b07a1448e22cc53e665449a12))
* give a refining run the last proposal and the old plan ([23f7bd7](https://github.com/petebeegle-lab/orthanc/commit/23f7bd796edd400232ee0721ba5fa638c7242729))
* give a refining run the other open issues and the open milestones ([9d1bacb](https://github.com/petebeegle-lab/orthanc/commit/9d1bacb0434144985dca3d239c4d15ce89a66e94))
* give Planning the tickets an earlier split created ([8087fed](https://github.com/petebeegle-lab/orthanc/commit/8087fed1cda8a77bf9ae2b96ca23b4a060d4cc37))
* let a repo set each agent lane's effort, and Refining's settings ([5704123](https://github.com/petebeegle-lab/orthanc/commit/57041233fcdea67a5d03ae21c4af852519d1274b))
* let a run return a list of tickets ([3960123](https://github.com/petebeegle-lab/orthanc/commit/3960123751c3b516cbc305f947796e64108df67a))
* let a split's ticket name the tickets that block it ([d6b1b2a](https://github.com/petebeegle-lab/orthanc/commit/d6b1b2a57a257fb057f89a45aa76cbb034090a14))
* link a split's tickets with "blocked by" ([552d755](https://github.com/petebeegle-lab/orthanc/commit/552d7556912bcb13c57042f37255c3c9a5604275)), refs [#140](https://github.com/petebeegle-lab/orthanc/issues/140)
* post a link to a run's live logs when it launches ([512f9e9](https://github.com/petebeegle-lab/orthanc/commit/512f9e982fd82c11f311b5d27d87485414d09aac)), refs [#111](https://github.com/petebeegle-lab/orthanc/issues/111)
* post a refining run's proposal and return the card to Backlog ([9aa9ea8](https://github.com/petebeegle-lab/orthanc/commit/9aa9ea809687532c897aad357fc6d02a00a09503))
* read a mistyped "Blocked by" line, and allow a split of one ticket ([5f9a356](https://github.com/petebeegle-lab/orthanc/commit/5f9a3560bc20066afef93a7fce6c0b2c10d21abd))
* read one issue, and tell when it is gone ([92a6563](https://github.com/petebeegle-lab/orthanc/commit/92a65632fcfe3453c527ef4015f14530cdb3e9e5))
* report active runs and log how each run finished ([29212dc](https://github.com/petebeegle-lab/orthanc/commit/29212dc4303fe3c3d686703988a0bdd6abb6564f))
* ship a Grafana dashboard to watch runs live ([a4a0303](https://github.com/petebeegle-lab/orthanc/commit/a4a0303c779226d4c12247830d9e001d5c759ef0))
* tell Planning when and how to split a big issue ([9d23e81](https://github.com/petebeegle-lab/orthanc/commit/9d23e81a14ab71b56bece6852c7491d20a815117))


### Bug Fixes

* don't show a successful run's result as an error ([20607bb](https://github.com/petebeegle-lab/orthanc/commit/20607bba7c572aec930cff0e7d8f21e0cea0abd9))
* give runs the whole plan when it contains a --- line ([8d07abf](https://github.com/petebeegle-lab/orthanc/commit/8d07abf88e3696208bfdc02504cdcbcfa280807f))
* keep runs starting however many retros a repository has ([cf88e95](https://github.com/petebeegle-lab/orthanc/commit/cf88e95ca8805bc5cf0f2865e2f9a4cb45d48b7c))

## [0.5.0](https://github.com/petebeegle-lab/orthanc/compare/orthanc-v0.4.0...orthanc-v0.5.0) (2026-12-26)


### Features

* check where a run may write, and scan its result for credentials ([aee0a1c](https://github.com/petebeegle-lab/orthanc/commit/aee0a1c2ce12094ef9c130b8f150c5b2e7db4a2b))
* choose which nodes agent runs may use ([4b31415](https://github.com/petebeegle-lab/orthanc/commit/4b314153e03112099946191a0e9b109c213e79d6))
* choose which nodes agent runs may use ([2ff2d3e](https://github.com/petebeegle-lab/orthanc/commit/2ff2d3e9a3913362a7ecec75ae3d7953c8e6fe58))
* **engine:** give Building runs the pull request's discussion and diff ([2c4a1da](https://github.com/petebeegle-lab/orthanc/commit/2c4a1dac28bd1d71078c5013374e0c6d358d763e)), refs [#55](https://github.com/petebeegle-lab/orthanc/issues/55)
* give the next run the question it asked ([6a9205e](https://github.com/petebeegle-lab/orthanc/commit/6a9205e9945cee7107bc2018d9ab16099a43dc53)), refs [#97](https://github.com/petebeegle-lab/orthanc/issues/97)
* keep each run's transcript until its card leaves the board ([1ea6352](https://github.com/petebeegle-lab/orthanc/commit/1ea635234caeafd20c79b6c0e46c0d767509842b))
* let a run push to another repository and read saved transcripts ([a1037f2](https://github.com/petebeegle-lab/orthanc/commit/a1037f2268719c5dd455e2dfa55973a8fcec9235))
* list every pull request on a branch ([e318def](https://github.com/petebeegle-lab/orthanc/commit/e318defc32f1ae559db8e3d7626629460c3ac95c))
* push a timed-out run's commits before the deadline ([403637c](https://github.com/petebeegle-lab/orthanc/commit/403637c68d2073224a23d35ae39bd5bbe7a32f3a))
* record a run's push repository, and require labContext for the retro ([9f8a59e](https://github.com/petebeegle-lab/orthanc/commit/9f8a59e3630e823b3bc986a795d7f15ddc1b182e))
* run a retro when a card is done ([aaf758c](https://github.com/petebeegle-lab/orthanc/commit/aaf758c9a1bfcf4df9e79d2a0dfaf49e5ef5fca8))
* stop Claude at a set time and push what a timed-out run committed ([e1ef957](https://github.com/petebeegle-lab/orthanc/commit/e1ef957f6c8f36fa62bae6dda5b5dca5f77f4084))
* store a run's transcript in a ConfigMap ([9ff2beb](https://github.com/petebeegle-lab/orthanc/commit/9ff2beb75fabb66e92d4924fc827ad44897dd085))
* warm the Go build cache in the agent image ([4ee7979](https://github.com/petebeegle-lab/orthanc/commit/4ee7979ec8b72f8010a236a5c7f0ef78e697ffe2))


### Bug Fixes

* don't delete transcripts after an incomplete board read ([5350ed5](https://github.com/petebeegle-lab/orthanc/commit/5350ed51ec47f3670a3b8bcb638390f569e8ec46))
* don't retry a run that timed out ([767ed66](https://github.com/petebeegle-lab/orthanc/commit/767ed66291e38ba3a21190bd919e1c563ffbe875))
* scan binary files and merge commits for the run's credentials ([1dadee0](https://github.com/petebeegle-lab/orthanc/commit/1dadee0e5a5e95ee017817b0a859bbfa0be50334))
* stop go's telemetry racing the setup tests' cleanup ([5a5937c](https://github.com/petebeegle-lab/orthanc/commit/5a5937c950e7ded263128c733fd92e3ef913a21b))

## [0.4.0](https://github.com/petebeegle-lab/orthanc/compare/orthanc-v0.3.0...orthanc-v0.4.0) (2026-12-26)


### Features

* add gcc, helm and python3 to the agent image ([69ada02](https://github.com/petebeegle-lab/orthanc/commit/69ada02252a383184178cd6674e30bc7763e9b0a))
* add make check and fail the chart tests without helm ([c41fd60](https://github.com/petebeegle-lab/orthanc/commit/c41fd6080c3fdaf3bfc7e73bc985141681b12182))
* add the labContext value and document the lab context ([936c08f](https://github.com/petebeegle-lab/orthanc/commit/936c08f113ac6a9e17fc4ec0a2038c53490f574c))
* **engine:** ask builds for test evidence in the summary ([a05c966](https://github.com/petebeegle-lab/orthanc/commit/a05c966ad1aa51b9a8ff0ad9d8d19113cd03c34c))
* **engine:** ask builds to run the checks the repository names ([d3847e8](https://github.com/petebeegle-lab/orthanc/commit/d3847e8673ca93c5cf720a6545a8d1c57595828d))
* **engine:** give runs the lab context and hold launches when it can't be read ([936e9fd](https://github.com/petebeegle-lab/orthanc/commit/936e9fd644e1fd3305afaf331a77017464597c04))
* **engine:** point the planning and building prompts at the shared skills ([2fdae20](https://github.com/petebeegle-lab/orthanc/commit/2fdae205452d404f87aea49224a4cd6d9227b15e)), refs [#61](https://github.com/petebeegle-lab/orthanc/issues/61)
* **labcontext:** read the lab's context repo at its default branch ([2fb77f2](https://github.com/petebeegle-lab/orthanc/commit/2fb77f200a6e0401285771669691f14ab6690175))
* **runner:** mount the lab's files read-only in the claude step ([681e6ba](https://github.com/petebeegle-lab/orthanc/commit/681e6baf7d76fbd806382826cf597c82270c275d))


### Bug Fixes

* **engine:** keep agent text in a failure reason from defeating the retry cap ([054d6c5](https://github.com/petebeegle-lab/orthanc/commit/054d6c56e96c01602307d68efa39f5b85d513049))
* hold on Claude's usage limit by its API error and name the failed init step ([1ce8aad](https://github.com/petebeegle-lab/orthanc/commit/1ce8aade9b3b8a163b94735fc48862abe80cf346))
* **runner:** share claude's config directory with setup ([c7087bc](https://github.com/petebeegle-lab/orthanc/commit/c7087bc0e58df5e7624e9ba708976ec6e6700376))


### Performance Improvements

* download the agent image's golangci-lint and ko ([6fc38dc](https://github.com/petebeegle-lab/orthanc/commit/6fc38dc81a973891a938c1b28e2c182b25c09cd0))

## [0.3.0](https://github.com/petebeegle-lab/orthanc/compare/orthanc-v0.2.0...orthanc-v0.3.0) (2026-12-26)


### Features

* add a setup step that installs skills and dependencies ([a4363bb](https://github.com/petebeegle-lab/orthanc/commit/a4363bb6bacc3d237e770d18729002a5c7aaf88f))
* apply repo settings when launching runs ([4ed0173](https://github.com/petebeegle-lab/orthanc/commit/4ed017316944f25fece1faeb5f45de8ebba13851))
* carry Claude's token counts and cost in the run outcome ([776f8cd](https://github.com/petebeegle-lab/orthanc/commit/776f8cd652d3d2f6d90253373c904ec3160dc590))
* make the chart's controller scrapeable ([22d809d](https://github.com/petebeegle-lab/orthanc/commit/22d809dbdf9513a09c9fc2757f30cfac27bf02fb))
* read per-repo settings from .github/orthanc.yaml ([5a7e897](https://github.com/petebeegle-lab/orthanc/commit/5a7e89781bd63c403f51aa8a573e1ebae92b7ebe))
* record run metrics and link every comment to its logs ([e9912dd](https://github.com/petebeegle-lab/orthanc/commit/e9912ddf5491f839ff4f5cd37d59014ff634b0e6))
* run agent Jobs on Claude Opus 5.6 at medium effort ([6bbf84a](https://github.com/petebeegle-lab/orthanc/commit/6bbf84a01027a405a0b696d8c156991ae088d5f6))
* serve Prometheus metrics from the controller ([90ff26d](https://github.com/petebeegle-lab/orthanc/commit/90ff26d46e7138491d28cde45f749d01874f1d9a))


### Bug Fixes

* drop the mattpocock/skills download from setup ([28485ee](https://github.com/petebeegle-lab/orthanc/commit/28485ee2c994f3f61a6f41a464adc4dde96a1bc9))
* pause with the Blocked lane, drop label settings ([08c68cc](https://github.com/petebeegle-lab/orthanc/commit/08c68cc5ee94c166f6142467c0d208114919cead))
* push a first build even when main moved during the run ([c5973bc](https://github.com/petebeegle-lab/orthanc/commit/c5973bc761abfdf6f89892526fbb06a95883c718))
* return a rebuild with nothing to add to PR Review when its PR is open ([4921243](https://github.com/petebeegle-lab/orthanc/commit/4921243a753c721299b855e701f2f27597cc3d41))
* return a rebuild with nothing to add to PR Review when its PR is open ([1accef9](https://github.com/petebeegle-lab/orthanc/commit/1accef9371b7fe92c879d28968573d0ee9c456c4))
* treat an oversized or directory path in the repo settings as invalid ([1655d56](https://github.com/petebeegle-lab/orthanc/commit/1655d568ff6d9d68a71c83fb0f385bae4355bc28))

## [0.2.0](https://github.com/petebeegle-lab/orthanc/compare/orthanc-v0.1.2...orthanc-v0.2.0) (2026-12-20)


### Features

* configure the run limit and back-off in the chart ([6bf7895](https://github.com/petebeegle-lab/orthanc/commit/6bf789578fe88b8c761f05064bd4bdb0f9fe3022))
* let a finished Job carry a retry-at hold ([faa8eff](https://github.com/petebeegle-lab/orthanc/commit/faa8eff1e43e87fd84bd042fc27d3f9bd6bb47e3))
* limit concurrent runs, queue the rest and hold on the usage limit ([482e489](https://github.com/petebeegle-lab/orthanc/commit/482e489bafe9d2dd7d31c7d4501a185c67ae88cc))
* record a Claude usage limit as a held outcome ([f52eaed](https://github.com/petebeegle-lab/orthanc/commit/f52eaeda4eebaab00d35d06bd6ef5c4e570c15d5))
* retry a failed run once, then block the card ([12be2a9](https://github.com/petebeegle-lab/orthanc/commit/12be2a94a565f3e7fc51807ab5957a49b94dced3))


### Bug Fixes

* label the plan comment without a heading ([f927a43](https://github.com/petebeegle-lab/orthanc/commit/f927a43e5a3ad8da4edd252feb08363aeb5905bd))


### Performance Improvements

* build agent image tools in their own cacheable stage ([481b3c0](https://github.com/petebeegle-lab/orthanc/commit/481b3c05c0b6d7fa14f3ad8d8ca7039aecbe5ebc))

## [0.1.2](https://github.com/petebeegle-lab/orthanc/compare/orthanc-v0.1.1...orthanc-v0.1.2) (2026-12-20)


### Bug Fixes

* release a new agent Job with a patch, not an update ([11e4cee](https://github.com/petebeegle-lab/orthanc/commit/11e4cee5d74d1e5a1bedcb29fb9f64cd6009524b))
* release a new agent Job with a patch, not an update ([ae8d001](https://github.com/petebeegle-lab/orthanc/commit/ae8d001e5ed296ad6792f64602a77bc9555afe7f))

## [0.1.1](https://github.com/petebeegle-lab/orthanc/compare/orthanc-v0.1.0...orthanc-v0.1.1) (2026-12-20)


### Bug Fixes

* link the agent image and the chart to the repository on GHCR ([41ce8bf](https://github.com/petebeegle-lab/orthanc/commit/41ce8bfe90ab6735a031b079cdbdca84aa9473f6))
* link the agent image and the chart to the repository on GHCR ([57eff7f](https://github.com/petebeegle-lab/orthanc/commit/57eff7fa434f62b069ef33d5e5def7d43145be74))
* make Secret files readable by non-root pods, and accept flattened App keys ([f6a0f78](https://github.com/petebeegle-lab/orthanc/commit/f6a0f78a910aa9508ce06e116f13dd7a8b87948c))
* make Secret files readable by non-root pods, and accept flattened App keys ([40f9076](https://github.com/petebeegle-lab/orthanc/commit/40f9076b4ce09b5e683c22f6453228fa91165d6c))
* publish releases without ko's SBOM, and allow re-publishing a tag ([9eb0df5](https://github.com/petebeegle-lab/orthanc/commit/9eb0df5626ac57d06d4c0cefe0607539ba9c5b6a))
* publish releases without ko's SBOM, and allow re-publishing a tag ([3610d7f](https://github.com/petebeegle-lab/orthanc/commit/3610d7fa25e06c4e71e7bce3e63328be740315ce))

## 0.1.0 (2026-12-19)


### Features

* drive the Planning and Building lanes ([3743de4](https://github.com/petebeegle-lab/orthanc/commit/3743de479630835f6230bc571c588b6be18af0de))
* drive the Planning and Building lanes ([4ec5f72](https://github.com/petebeegle-lab/orthanc/commit/4ec5f722afc1e55c0e2f819c4af4af89b0198ec6)), refs [#5](https://github.com/petebeegle-lab/orthanc/issues/5)
* package orthanc as a Helm chart ([13f02e9](https://github.com/petebeegle-lab/orthanc/commit/13f02e903ef0bc6728ffc8125408fda767133810))
* package orthanc as a Helm chart ([5d401cd](https://github.com/petebeegle-lab/orthanc/commit/5d401cdd4b9814128946974e869651b8cec1c426)), refs [#6](https://github.com/petebeegle-lab/orthanc/issues/6)
* read the board as the GitHub App, with the allowlist and orthanc setup ([0712d36](https://github.com/petebeegle-lab/orthanc/commit/0712d368a8af20e9cc57aba61a64e13e004e8cc1))
* read the board as the GitHub App, with the allowlist and orthanc setup ([f6acc80](https://github.com/petebeegle-lab/orthanc/commit/f6acc801231a49307ef5eb44e6243b34e76fcbde)), refs [#3](https://github.com/petebeegle-lab/orthanc/issues/3)
* run an agent as a fenced Kubernetes Job ([f9654c3](https://github.com/petebeegle-lab/orthanc/commit/f9654c3231ce35d7a96a4d71dc3c277b416291d8))
* run an agent as a fenced Kubernetes Job ([0672302](https://github.com/petebeegle-lab/orthanc/commit/0672302dfb1a4840f7201897f6c9f4d540e41111)), refs [#4](https://github.com/petebeegle-lab/orthanc/issues/4)
