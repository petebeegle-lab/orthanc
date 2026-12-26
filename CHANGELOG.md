# Changelog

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
