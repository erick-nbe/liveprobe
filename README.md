# LiveProbe

**TUI nativa em Go para probe técnico de streams HLS, LL-HLS, LHLS, DASH e LL-DASH.**

O LiveProbe baixa todas as variantes/renditions descobertas, analisa playlists/manifestos, inicializações, segmentos, parts, chunks e fragmentos **enquanto o download acontece**, e mostra codecs, resolução, FPS, keyframes, B-frames, validade, latência, throughput, TTFB, problemas de continuidade e compatibilidade — tudo em uma interface de terminal interativa.

Sem `ffprobe`/`ffmpeg` em runtime: os containers e bitstreams são interpretados nativamente (MPEG-TS, fMP4/CMAF, WebM/Matroska, ADTS, MP3, AC-3, WebVTT, TTML), com analisadores incrementais pensados para testes de carga. A TUI tem 7 abas (incluindo **ABR** e **Preview**), navegação por teclado e **mouse** (clique em abas/botões/linhas/células, hover e scroll), preview de thumbnails/sprites/legendas no terminal e **tooltips/glossário** para termos técnicos.

![CI](https://img.shields.io/badge/tests-go%20test%20.%2F...-brightgreen) ![Go](https://img.shields.io/badge/Go-1.26-00ADD8)

---

## Destaques

- **HLS / LL-HLS / LHLS**
  - Master e media playlists (RFC 8216 / 8216bis): `EXT-X-STREAM-INF`, `EXT-X-I-FRAME-STREAM-INF` (playlists de I-frame são baixadas e analisadas como variantes `iframe`), `EXT-X-MEDIA` (áudio, legendas, ângulos de vídeo), `EXT-X-SESSION-DATA`, `EXT-X-SESSION-KEY`, `EXT-X-DEFINE` (substituição de variáveis e `QUERYPARAM`), `EXT-X-START`, `INDEPENDENT-SEGMENTS`, `EXT-X-MAP` (inclusive com `BYTERANGE`), `EXT-X-KEY`, `EXT-X-BYTERANGE`, `EXT-X-GAP`, `EXT-X-BITRATE`, `EXT-X-PROGRAM-DATE-TIME`, `EXT-X-DISCONTINUITY`, `EXT-X-DATERANGE` (tipado: ID/CLASS/START/END/DURATION/PLANNED-DURATION/END-ON-NEXT/SCTE35/atributos X-), `EXT-X-SKIP` (delta updates), `EXT-X-RENDITION-REPORT`, `EXT-X-PART-INF`, `EXT-X-PART`, `EXT-X-SERVER-CONTROL` (`CAN-BLOCK-RELOAD`, `CAN-SKIP-UNTIL`, `HOLD-BACK`, `PART-HOLD-BACK`), `EXT-X-PRELOAD-HINT`, `EXT-X-PREFETCH`/`EXT-X-PREFETCH-DISCONTINUITY` (LHLS) e aliases Twitch/IVS `EXT-X-TWITCH-PREFETCH`/`EXT-X-TWITCH-PREFETCH-DISCONTINUITY` + `EXT-X-TWITCH-LIVE-SEQUENCE`/`ELAPSED-SECS`/`TOTAL-SECS`, e **Image Media Playlists** (`EXT-X-IMAGE-STREAM-INF` no master, `EXT-X-IMAGES-ONLY` e `EXT-X-TILES` com RESOLUTION/LAYOUT/DURATION por segmento).
  - Renovação de playlists ao vivo com **blocking reload** (`_HLS_msn`/`_HLS_part`) e fallback automático para polling; detecção de `X-Prefetch` em headers HTTP. **Master playlists são recarregadas em live**: novas variantes/renditions/I-frame playlists são adicionadas e URLs com tokens rotativos são atualizadas nos runners existentes sem duplicar variantes.
  - `EXT-X-PREFETCH` (e `EXT-X-TWITCH-PREFETCH`) e `PRELOAD-HINT` são baixados progressivamente antes de aparecerem como segmentos/parts; falhas transitórias (404/425) são repetidas com backoff curto, e o item é deduplicado quando aparece oficialmente na playlist.
  - Criptografia: **AES-128, AES-256-CBC, AES-256-CTR** (inclusive init sections `EXT-X-MAP` criptografadas) com decriptação incremental para análise; **`SAMPLE-AES`** é decriptado em nível de amostra para **MPEG-TS** (H.264/HEVC com pattern 1:9 e AAC/AC-3/E-AC-3) e para **fMP4/CENC** quando init/chave identity estão disponíveis; DRM não-identity é identificado e sinalizado.
- **DASH / LL-DASH**
  - MPD: `BaseURL` hierárquico **com `BaseURL@serviceLocation`**, `Period` (inferência de `start`/`duration`), `AdaptationSet`, `Representation`, `SegmentTemplate` (`duration` e `SegmentTimeline`, `startNumber`, `presentationTimeOffset`, `availabilityTimeOffset`, `availabilityTimeComplete`, `$Number$`, `$Time$`, `$Bandwidth$`, `$RepresentationID$`, formatos `%05d`, `$$`), `SegmentList`, `SegmentBase` + `sidx`/WebM `Cues` (faixas de bytes, inclusive `RepresentationIndex` com range e **`sidx` hierárquico com referências tipo 1**), representação de **segmento único via `BaseURL`** (ex.: WebVTT sidecar com BOM UTF-8), `EventStream` (scheme/value/timescale/Event, inclusive **side-loading via `xlink:href`**), **`InbandEventStream`** (eventos in-band/`emsg` com scheme/value), `Resync`, **`ContentSteering`** (consulta HTTP ao servidor JSON, `PATHWAY-PRIORITY`, `RELOAD-URI`, `TTL`, **síntese de `PATHWAY-CLONES` com `BASE-ID`/`ID`/`URI-REPLACEMENT` `HOST` + `PARAMS`**, seleção de `BaseURL@serviceLocation` com fallback `defaultServiceLocation` e propagação dos `PARAMS` para init/segmentos), **`PatchLocation`/MPD Patch XML** (`urn:mpeg:dash:schema:mpd-patch:2020`: `add`/`replace`/`remove` com XPath ampliado — caminho absoluto e descendente `//`, wildcard `*`, múltiplos predicados, `[N]`, `last()`, `position()`, `@attr`, `@attr='v'`, `@attr!='v'`, existência `[@attr]`, `@*`, `contains()`, `starts-with()`, `text()`, `/text()`, `pos=prepend/append/before/after`, `type="@attr"` e múltiplos nós por operação — validação de `mpdId`/`originalPublishTime`/`publishTime` e fallback automático para MPD completo), `xlink:href` em **`Period`, `AdaptationSet`, `Representation` e `EventStream`** (onLoad imediato; `onRequest` lazy por período/escopo ativo, com herança de atributos e profundidade limitada), `ContentProtection` (CENC/cbcs, Widevine, PlayReady, FairPlay, ClearKey, PSSH), `AudioChannelConfiguration`, `Role`, `UTCTiming` (`direct`, `http-iso`, `http-xsdate`, `http-head`), `Location`, `ServiceDescription`/`Latency`, `mediaPresentationDuration`.
  - MPD dinâmico: refresh periódico com `ETag`/`If-Modified-Since`, sincronização de relógio via `UTCTiming`, cálculo de disponibilidade por `availabilityStartTime` + `Period@start` + `availabilityTimeOffset`/`Complete`, janela `timeShiftBufferDepth`, múltiplos períodos com troca de variantes, backfill configurável e acompanhamento contínuo da borda ao vivo. **SegmentTemplate, SegmentList e SegmentBase (sidx/WebM Cues) são agendados em live**; SegmentBase mantém cache do índice e aplica PTO/ATO sobre a apresentação.
  - Segmentos LL-DASH com `availabilityTimeComplete=false` são baixados em streaming e analisados chunk por chunk (ex.: `skv`, `cmafref` Akamai).
  - **Decriptação CENC/ClearKey**: aquisição automática de chaves via `clearkey:Laurl` (POST ClearKey com os KIDs do `tenc`) ou `--key KID:KEY`; decriptação de amostras `cenc`/`cens` (AES-CTR) e `cbc1`/`cbcs` (AES-CBC, inclusive pattern `crypt_byte_block`/`skip_byte_block`, IV constante e reset por subsample) com mapa de subsamples (`senc`) antes da análise de bitstream; HLS AES-128/256-CBC/CTR e `SAMPLE-AES` (MPEG-TS e fMP4/CENC) também são decriptados quando há chaves.
- **Análise nativa de mídia (incremental, streaming)**
  - **MPEG-TS**: PAT/PMT, PES, PCR, continuidade (CC errors), perda de sync, flags de random access; extração de H.264/H.265/AAC ADTS/MP3/AC-3/E-AC-3/ID3/SCTE-35/legendas DVB; cabeçalhos PES com PTS/DTS.
  - **fMP4 / CMAF**: `ftyp/styp`, `moov` (`trak`, `tkhd`, `mdhd`, `hdlr`, `stsd`, `avcC`, `hvcC`, `av1C`, `vpcC`, `esds`, `dOps`, `dac3`, `dec3`, `colr`, `pasp`, `sinf`, `tenc`/`schm`, `mvex`/`trex`, `pssh`), `sidx`, `prft`, `emsg` (scheme/value extraídos e reportados), `moof` (`mfhd`, `tfhd`, `tfdt`, `trun`), `mdat` transmitido em tempo real com parser de amostras/NALs à medida que os bytes chegam.
  - **WebM / Matroska**: EBML/Info/Tracks, `TimecodeScale`, Cues (`CuePoint`/`CueClusterPosition`), Clusters, SimpleBlock/BlockGroup, lacing Xiph/fixed/EBML, VP8/VP9 (keyframe pelo header não comprimido), Opus/Vorbis/AAC, legendas WebVTT; `SegmentBase` WebM usa Cues para gerar faixas de bytes dos clusters. **`CodecPrivate`/headers detalhados**: VP9 feature list (`Profile`, `Level`, bit-depth, chroma → codec string `vp09...`), **AV1 `av1C`** (`av01.P.LLT.DD.M.CCC...`), **Vorbis** (Xiph-laced identification/comment: canais, sample rate, bitrate nominal, vendor), **OpusHead** (canais, pre-skip, input rate, gain, mapping) e **VP8** (keyframe header: dimensões, versão, escala); metadados `Colour` do Matroska alimentam primárias/transfer/matrix/HDR/codec string; **H.264 `avcC` e HEVC `hvcC`** em `CodecPrivate` são interpretados (perfil/level/SPS/VPS/PPS/cor).
  - **Imagens / thumbnails (DASH e HLS)**: validação nativa de **JPEG** (SOI/SOF/SOS/EOI, baseline/progressive, dimensões, componentes, sampling factors), **PNG** (IHDR/IEND, bit depth, color type), **GIF** e **WebP** (VP8/VP8L/VP8X); `EssentialProperty` `http://dashif.org/thumbnail_tile` e sprites HLS `EXT-X-TILES` são parseados, o grid é fatiado em frames individuais para o Preview e a resolução validada contra o sprite decodificado (HLS: tile declarado × colunas/linhas).
  - **Legendas**: WebVTT/TTML continuam com contagem de cues e validação de BOM/estrutura; os primeiros cues (até 12 por segmento) têm texto e tempos extraídos como frames de preview de texto.
  - **Codecs**: H.264 (SPS, perfil/level, resolução, crop, SAR, FPS VUI, bit depth, chroma, primárias/transfer/matrix/HDR, `avc1.PPCCLL`), H.265/HEVC (PTL, perfil/tier/level, SPS, resolução, FPS VUI, HDR, codec string ISO 14496-15), AAC (AudioSpecificConfig, LC/HE-AAC v1/v2, `mp4a.40.*`), MP3, AC-3/E-AC-3, AV1/VP9 (config record), WebVTT, TTML. B-frames via `slice_type` real do bitstream, keyframes IDR/IRAP/CRA, intervalos de keyframe, amostras por tipo (I/P/B), `ctts`/PTS/DTS.
  - **Validação**: container válido/truncado, caixa/`moof` sem amostras, tamanho de amostra divergente, TS sem PAT/PMT (em variantes `iframe`, fatias só de PES/IDR sem PAT/PMT são validadas por `stream_id` + NALs Annex-B), erros de sync/continuidade, ADTS/AC-3 com erros de sync, frame inicial não-keyframe, duração declarada × medida, codec/resolução/FPS declarados × medidos, gaps/overlaps de timeline entre segmentos consecutivos, warnings de hold-back LL-HLS, `PART-TARGET` ausente, WebVTT com BOM UTF-8, etc. **LCEVC SEI** (T.35 `0xB4`/`0x0050` ou UUID `LCEVC` em H.264/HEVC, TS e fMP4) é detectado e evita falso `resolution-mismatch` entre a camada base e a resolução realçada declarada; **LCEVC dual-track (`lvc1`/`lvc2`)** é validado via `lvcC` v1 (ISO/IEC 14496-15 §13.3.3.2: profile/level, chroma/bit depth, lengthSize, resolução de saída, flags `sc/gc/ai_in_stream` e arrays de NALs), com a resolução realçada comparada à declarada.
- **TUI (Bubble Tea + Lip Gloss)**
  - Landing com **logo pixel 5×5** em gradiente teal/violeta, tagline, chips de capacidade, card de URL e botões `Enter · Probe` / `Ctrl+U clear` clicáveis; versão compacta para terminais estreitos.
  - 7 abas responsivas: **Overview** (KPIs com tooltips, gráficos sparkline, perfil, downloads ativos, últimas issues), **Variants** (tabela + detalhe), **ABR** (ladder + score + checks + modal), **Segments** (ativos + concluídos, filtros), **Preview** (grid multi-preview assíncrono com imagens/sprites/cues de legenda), **Manifest** (seções + features + raw), **Issues** (filtro por severidade).
  - Barra de abas com botões **Pause/Resume · Export · New · ?** clicáveis; clique em linha/célula seleciona e segundo clique abre detalhes; wheel rola listas, modais, ajuda e páginas do preview; hover destaca e mostra tooltip contextual no rodapé.
  - Modal de detalhes com scroll para variante, rung ABR, segmento/chunk (tracks, samples, tabela de frames/NALs, gráfico de chegada de chunks, HTTP, timing, warnings/notes), manifest bruto, preview ampliado e glossário (`i`).
  - **Tooltips técnicos**: glossário embutido (~90 termos: tags HLS, DASH, codecs, containers, CENC/DRM, LCEVC, ABR, preview...) aplicado automaticamente a termos visíveis (hover) + tooltips específicos em abas, botões, KPIs, colunas do ABR, linhas e células do preview; `i` abre glossário contextual da aba/seleção; `?` lista atalhos, mouse e conceitos.
  - Navegação por teclado, cursor, ajuda (`?`), pausa (`p`), exportação JSON (`e`), novo probe (`n`), quit (`q`).
- **ABR, Preview e interação**
  - **ABR ladder**: a cada snapshot o LiveProbe agrupa as renditions por período/AdaptationSet e separa **ladders paralelas por codec** (ex.: AVC e HEVC no mesmo master HLS). Valida ordenação resolução/FPS × banda, duplicatas próximas (mesmo codec), gaps/adjacências de banda, passos grandes de resolução, bitrate declarado × medido nos segmentos, codecs/HDR/FPS mistos, saúde das renditions (tasks falhas/erros) e alinhamento de intervalo de keyframes/GOP. Resultado em `abr` no JSON, secção `ABR ladder` no headless, feature `ABR ladder` e **aba ABR** com tabela, score, checks e modal por rung.
  - **Preview**: a engine captura bytes limitados de imagens (`image/*` DASH, `.jpg/.png` HLS, sprites `EXT-X-TILES`) e payloads de legenda WebVTT/TTML; a **aba Preview** renderiza **até 4 previews simultâneos** em grid (4/2/1), fatia sprites `thumbnail_tile`/`TILES` em frames, pagina (`pgup/pgdn`/`[`/`]`), roda slideshow (`space`), dá zoom (`enter`/clique duplo) e usa blocos half-block truecolor (`▀`) com fallback ASCII sem cor. Decodifica JPEG/PNG/GIF/WebP nativamente (WebP via `golang.org/x/image/webp`).
  - **TUI**: 7 abas (**Overview, Variants, ABR, Segments, Preview, Manifest, Issues**), logo em pixel wordmark 5×5, barra de abas responsiva com botões clicáveis (Pause/Resume, Export, New, Help), **mouse** (clique marca seleção; segundo clique abre detalhes; wheel rola listas/modais/help/preview; hover destaca e mostra tooltip), **tooltips/glossário** automáticos em termos técnicos (`i` abre glossário contextual; `?` ajuda atualizada) e modal de preview com texto/imagem.
- **Performance**
  - Pool de workers configurável (`--concurrency`), transporte HTTP otimizado (HTTP/2, keep-alive, sem compressão, buffers reutilizados via `sync.Pool`), análise incremental sem spawn de processos, deduplicação por URL+range, backpressure pelo canal de tarefas.
  - Em teste de fumaça com Mux LL-HLS (8 s, 64 workers): 126 tarefas, 23,7 MiB, ~0,4 s de CPU total, RSS máximo ~27 MB.

---

## Instalação e uso

Requer **Go 1.26+**.

```bash
go build -o liveprobe .
./liveprobe                 # abre a TUI na tela de entrada
./liveprobe 'https://stream.mux.com/....m3u8'   # TUI já iniciando o probe
./liveprobe --headless --duration 15s --segments 3 --json report.json '<url>'
```

### Flags

| Flag | Descrição |
|---|---|
| `--segments N` | Segmentos por variante (default `3`): em VOD amostra N segmentos distribuídos (0 = todos); em live faz backfill dos N mais recentes e depois segue a borda. |
| `--all` | Igual a `--segments 0` (todos os segmentos VOD). |
| `--concurrency N` | Workers de download (default `16`). |
| `--duration D` | Encerra após D (ex.: `30s`, `2m`). Em live, sem isso, roda até `q`/Ctrl+C (TUI) ou até ser interrompido (headless). |
| `--poll D` | Override do intervalo de refresh de playlist (default: blocking reload ou automático). |
| `--playlist-timeout D` | Timeout de fetch de playlist/MPD (default `15s`). |
| `--timeout D` | Timeout por requisição de mídia (default `45s`). |
| `--max-mb N` | Tamanho máximo de um segmento em MiB (default `128`). |
| `--no-prefetch` | Não busca `EXT-X-PREFETCH` / `PRELOAD-HINT`. |
| `--insecure` | Ignora validação TLS. |
| `--key KID:KEY` | Chave CENC/ClearKey explícita em hex (`KID_HEX:KEY_HEX`, repetível); complementa a aquisição automática via ClearKey `Laurl`. |
| `-H 'Name: Value'` | Header HTTP extra (repetível), ex.: `-H 'Authorization: Bearer ...'`. |
| `--user-agent S` | User-Agent customizado. |
| `--headless` | Executa sem TUI, imprime resumo e encerra. |
| `--json ARQ` | Exporta relatório JSON completo. `-` imprime apenas o JSON no stdout (headless). Na TUI, salva ao sair e com `e`. |
| `--no-color` | Desativa cores (TUI). |

### Atalhos da TUI

| Tecla | Ação |
|---|---|
| `1`…`5`, `Tab`/`Shift+Tab` | Trocar de aba (Overview, Variants, Segments, Manifest, Issues) |
| `↑`/`↓` ou `j`/`k` | Mover cursor / rolar |
| `PgUp`/`PgDn`, `g`/`G` | Página, topo, fim |
| `Enter` | Abrir detalhes do item selecionado |
| `Esc` | Fechar modal / cancelar |
| `v` (Segments) | Ciclar filtro de variante (All → cada variante) |
| `t` (Segments) | Ciclar filtro de tipo (All/Segments/Parts/Prefetch/Init) |
| `c` (Segments) | Limpar filtros |
| `←`/`→` ou `h`/`l` (Manifest) | Alternar entre manifest raiz e playlists de cada variante |
| `s` (Issues) | Ciclar filtro de severidade |
| `p` | Pausa/retoma o snapshot da UI (o engine continua) |
| `e` | Exportar relatório JSON |
| `n` | Novo probe (volta à tela de entrada com a URL atual) |
| `?` | Ajuda com scroll |
| `q`/`Ctrl+C` | Sair (cancela o probe) |

---

## Como o probe funciona

1. **Descoberta**: baixa a URL raiz e detecta HLS (`#EXTM3U`) ou DASH (`<MPD>`). Em HLS master, cria variantes para todos os `EXT-X-STREAM-INF` e renditions `EXT-X-MEDIA` com URI. Em DASH, resolve herança de `BaseURL`/segmentação e cria variantes para as representações do período ativo (dinâmico) ou de todos os períodos (estático).
2. **Runners de variante**: cada variante mantém sua própria máquina de refresh (playlist HLS ou coordenador DASH), resolve chaves AES, baixa a seção de inicialização (`EXT-X-MAP` / `Initialization`) e agenda tarefas.
3. **Fila + workers**: tarefas (`init`, `segment`, `part`, `prefetch`, `hint`) entram em um canal com deduplicação por variante+URL+range. Cada worker executa o download em streaming, alimenta o analisador incremental e publica o resultado.
4. **Análise incremental**:
   - HLS/DASH progressivo: cada bloco lido (`Read`) é entregue imediatamente ao parser TS/fMP4; eventos de chegada (tempo, bytes, samples, keyframes, B-frames) alimentam o gráfico de chunks do modal e o painel de downloads ativos.
   - Em fMP4, o `moof` é interpretado assim que chega e as amostras são processadas à medida que o `mdat` chega; em TS, os pacotes de 188 bytes são processados continuamente.
5. **Pós-processamento**: agrega estatísticas por variante e globais, checa consistência (declarado × medido, continuidade de timeline, keyframes, warnings), calcula Health Score e atualiza a TUI a ~8 Hz.

### Estrutura do repositório

```
main.go                    CLI, flags, modo headless, export JSON
internal/model/            estruturas compartilhadas (Snapshot, SegmentResult, Track, Issue, Feature, ...)
internal/netx/             cliente HTTP de alta concorrência, streaming com callbacks e timing
internal/hls/              parser HLS/LL-HLS/LHLS (master, media, parts, hints, prefetch, defines, ...)
internal/dash/             parser MPD (herança, templates, timeline, list, base, proteção, UTCTiming, ...)
internal/codec/            bit readers e parsers de codecs (H.264, H.265, AAC, MP3, AC-3/E-AC-3)
internal/media/            analisadores incrementais: MPEG-TS, fMP4/CMAF, WebM/Matroska, ADTS/MP3/AC-3/WebVTT/TTML/ID3
internal/engine/           orquestração, runners HLS/DASH, key/decriptação, fila/workers, métricas, regras
internal/ui/               TUI Bubble Tea (telas, tabelas, gráficos, modais, ajuda)
internal/engine/testdata/  fixtures TS/fMP4/WebM/JPEG gerados com FFmpeg para testes de integração
```

---

## Cobertura e limitações conhecidas

O objetivo é cobrir o máximo possível das especificações HLS (RFC 8216 / 8216bis e práticas Apple LL-HLS) e DASH-IF / ISO 23009-1. Estado atual:

| Área | Implementado | Observações / limites |
|---|---|---|
| HLS playlists | Master/media; refresh de master em live (novas variantes, renditions, I-frame e imagem, com atualização de URLs/tokens sem duplicar); LL-HLS parts/hints/blocking reload; LHLS prefetch (`EXT-X-PREFETCH` + alias Twitch `EXT-X-TWITCH-PREFETCH`, `X-Prefetch`); `EXT-X-I-FRAMES-ONLY`/`EXT-X-I-FRAME-STREAM-INF` (TS/fMP4/WebM); **Image Media Playlists** `EXT-X-IMAGE-STREAM-INF`/`EXT-X-IMAGES-ONLY`/`EXT-X-TILES` (sprites e tiles); delta skip; defines; byteranges; GAP; `EXT-X-DATERANGE` tipado; rendition reports; metadados Twitch (`TWITCH-LIVE-SEQUENCE`/`ELAPSED-SECS`/`TOTAL-SECS`) | Refresh de master usa 10 s (ou `--poll`); `EXT-X-DATERANGE` é exibido/resumido, não desenhado em timeline; HLS `EXT-X-CONTENT-STEERING` não é implementado |
| HLS criptografia | AES-128/256-CBC, AES-256-CTR, init criptografada (inclusive `EXT-X-MAP`); **`SAMPLE-AES` sample-level em MPEG-TS** (H.264/HEVC, AAC/AC-3/E-AC-3; tipos privados `0xDB`/`0xCF`/`0xC1`/`0xC2`) e **em fMP4/CENC** | DRM (FairPlay/Widevine HLS, `KEYFORMAT` não-identity), `SAMPLE-AES` em MPEG-TS com codecs fora dos suportados e chaves indisponíveis são sinalizados, sem decriptação |
| HLS codecs/containers | MPEG-TS, fMP4/CMAF, ADTS, MP3, AC-3/E-AC-3, WebVTT, TTML, H.264, H.265, AAC, MP3, AC-3/E-AC-3, ID3, SCTE-35 (contagem), CC embutido (SEI), **JPEG/PNG/GIF/WebP de Image Playlists** com captura para preview | VP9/AV1 em HLS têm codec/resolução do init; parsing de keyframe VP9 é feito no analisador WebM; HLS `EXT-X-IMAGE-STREAM-INF` exige `IMAGES-ONLY`/resolução coerente com tiles; preview não decodifica vídeo |
| DASH MPD | `SegmentTemplate` (duration + timeline r/-1), `SegmentList`, `SegmentBase` (`indexRange` + `RepresentationIndex` com `range`; `sidx` **hierárquico** tipo 1 até 4 níveis/8 MiB e WebM `Cues`), representação de segmento único via `BaseURL`, hierarquia de `BaseURL` **com `serviceLocation`**, multi-período, `ContentProtection`, `UTCTiming`, `ServiceDescription/Latency`, `Location`, `EventStream` + side-loading via `xlink:href`, `InbandEventStream`/`emsg`, `Resync`, **`ContentSteering` consultado via HTTP com síntese de `PATHWAY-CLONES` e seleção de `BaseURL@serviceLocation`** (`PATHWAY-PRIORITY`, `RELOAD-URI`, `defaultServiceLocation`, `HOST`/`PARAMS` propagados a init/segmentos), **MPD Patch XML ampliado** (`PatchLocation`, validação, `add`/`replace`/`remove`, XPath com `//`, `*`, predicados múltiplos/funções `contains`/`starts-with`, `last()`/`position()`, atributos/texto e múltiplos nós), `xlink:href` em `Period`/`AdaptationSet`/`Representation`/`EventStream` com **`onRequest` lazy** (onLoad imediato; elementos necessários ao período ativo/estático materializados após a primeira fase; períodos futuros de MPD dinâmico permanecem `deferred` até ficarem ativos) | `ContentSteering` usa `RELOAD-URI` e reporta TTL/clones; MPD Patch implementa o perfil XPath usado por DASH-IF/amostras (não XPath 1.0 completo com eixos arbitrários/funções POSIX) e cai para GET completo em caso de falha/expiração; `xlink` `onRequest` de escopos já ativos é resolvido antes do probe desses elementos |
| DASH dinâmico | Refresh com ETag, janela de disponibilidade, ATO/ATC, relógio UTC, troca de período, backfill e borda ao vivo; **SegmentTemplate, SegmentList e SegmentBase** agendados | SegmentBase usa cache de índice (TTL mínimo 200 ms/1 s); `availabilityTimeOffset` de SegmentList/SegmentBase é aplicado, mas `SegmentList` depende do MPD atualizado |
| DASH mídia/containers | fMP4/CMAF, **WebM/Matroska** (VP8/VP9/AV1/H.264/HEVC/Opus/Vorbis; init + Cues + clusters + lacing; VP9 `CodecPrivate`, AV1 `av1C`, H.264 `avcC`, HEVC `hvcC`, Vorbis/Opus headers, VP8 keyframe header, `Colour` metadata), **imagens/thumbnails JPEG/PNG/GIF/WebP** (SOF/IHDR/VP8X + `thumbnail_tile`), WebVTT/TTML sidecar (com BOM UTF-8), H.264/H.265/AAC/AC-3/E-AC-3/LCEVC (`lvc1`/`lvc2` como track fMP4 com `lvcC` v1), CENC/cbcs detectado, **CENC `cenc`/`cens`/`cbc1`/`cbcs`/ClearKey decriptado quando há chave** (`Laurl`/`--key`), `emsg` scheme/value reportado, **LCEVC SEI** detectado (H.264/HEVC, TS/fMP4) e **LCEVC dual-track `lvcC`** validado; HLS `SAMPLE-AES` MPEG-TS e fMP4/CENC decriptados | DRM não-ClearKey (Widevine/PlayReady/FairPlay), `SAMPLE-AES` em MPEG-TS com codecs não suportados e DRM sem chave/ClearKey sem licença não são decriptados (amostras e flags de sync são reportadas); LCEVC valida `lvcC`/SEI mas não decodifica a camada de enhancement |
| Legendas | WebVTT (HLS/DASH; segmento sem cues é válido; BOM UTF-8; sidecar single-segment) e TTML (sidecar DASH) com contagem de cues + extração de texto/tempos dos primeiros cues para frames de preview (até 12/segmento, 64 previews totais) | Renderização estilizada/posicionamento ASS/WebVTT não é feita; preview mostra texto puro com timestamp |
| ABR / ladder | Validação por período/AdaptationSet com separação de ladders paralelas por codec: ordenação resolução/FPS×banda, duplicatas próximas, espaçamento de banda, passos de resolução, bitrate declarado×medido, codecs/HDR/FPS mistos, saúde das renditions e variação de keyframe/GOP; score/checks via JSON, headless e aba ABR | Baseado em metadados declarados + segmentos amostrados (default 3); com amostra pequena o bitrate medido pode ficar bem abaixo do declarado (reportado como info, não erro); ladders AVC/HEVC são validadas separadamente |
| Preview / TUI | 7 abas responsivas, logo pixel, mouse (clique seleção/segunda vez detalhes, botões, wheel, hover), tooltips/glossário (`i`/`?`), preview multi-célula (4/2/1) de imagens DASH/HLS e tiles `thumbnail_tile`/`EXT-X-TILES`, frames de texto WebVTT/TTML, slideshow, zoom, JPEG/PNG/GIF/WebP, truecolor/ASCII | Preview cobre imagens/sprites/legendas (não decodifica frames de vídeo H.264/HEVC/AV1/VP9); bytes de imagem ficam só em memória (`previews` no JSON exporta só metadados), limite 64 previews / 24 MiB / 4 MiB por recurso; `EXT-X-TILES` assume sprite = RESOLUTION×LAYOUT para validação; mouse depende do suporte do terminal |
| Timeline | Checagem de gaps/overlaps entre segmentos consecutivos (live e VOD não amostrado) | Em VOD amostrado (default 3 segmentos), gaps entre amostras não são reportados |

---

## Testes e validação realizados

```bash
go test ./...
go test -race ./internal/engine ./internal/ui
go vet ./...
```

- **Testes unitários**: parsers de codec (AudioSpecificConfig HE-AAC/AAC-LC, ADTS, MP3, AC-3, SPS H.264, codec strings H.264/HEVC), HLS inline (atributos, parts, byteranges, defines, hints, criptografia, **DATERANGE**), DASH inline (herança de BaseURL, template, timeline, ContentProtection/DRM, expansão de template, **EventStream/Resync/xlink em Period/AdaptationSet/Representation/EventStream**, **InbandEventStream**, **ContentSteering/BaseURL serviceLocation**, **MPD Patch XML**, **segmento único BaseURL**), mídia (WebVTT vazio/BOM, TTML, **trex antes de trak**, WebM VP9/VP8/AV1/Opus/Vorbis + CodecPrivate/headers, **JPEG/PNG/GIF/WebP**, emsg, MP4/TS, **TS I-frame sem PAT/PMT**), UI (landing, dashboard vazio em vários tamanhos, larguras de linha).
- **Testes de integração mock** (engine):
  - `TestLHLSMock`: playlist LHLS (`EXT-X-PREFETCH` + header `X-Prefetch`), segmento que retorna 404 nas duas primeiras tentativas e depois é servido em chunks; valida retry, dedupe quando o segmento aparece na playlist, análise TS progressiva, eventos de chunk, features e HTTP; tentativas transitórias não contam como falha final.
  - `TestTwitchPrefetchAlias` / `TestTwitchPrefetchAndMetadata`: alias `EXT-X-TWITCH-PREFETCH` e metadados Twitch.
  - `TestLiveRetryNotCountedAsFailure`: retry de HTTP 425 ao vivo sem contabilizar falha final nem issue de erro.
  - `TestHierarchicalSidx`: `sidx` tipo 1 em dois níveis expandido para faixas de bytes folha.
  - `TestHLSMasterRefreshAndIFrame`: master live com tokens rotativos, nova variante adicionada no refresh e playlist `EXT-X-I-FRAMES-ONLY` com `EXT-X-BYTERANGE` apontando para um PES/IDR sem PAT/PMT; valida atualização de URL sem duplicatas, variante `iframe` e validação TS inferida.
  - `TestDynamicSegmentList` / `TestDynamicSegmentBase`: MPDs dinâmicos com `SegmentList` e `SegmentBase` (init + sidx + subsegmentos por byte-range, disponibilidade por AST+ATO).
  - `TestStaticSegmentBaseRepresentationIndexRange`: `RepresentationIndex range=...`.
  - `TestStaticSegmentBaseWebM`: init + Cues + clusters WebM/VP9+Opus via byte ranges.
  - `TestDASHEngineXLinkEventStreamResync` / `TestDASHEngineXLinkElements`: resolução HTTP de `Period`, `AdaptationSet`, `Representation` (`onRequest`) e `EventStream` com `xlink:href`, herança de atributos, side-loading de eventos, features/summary e `Resync`.
  - `TestStaticSingleSegmentWebVTTBOM`: representação com apenas `BaseURL` e WebVTT sidecar com BOM UTF-8.
  - `TestDASHEngineContentSteeringSelection`: endpoint JSON de Content Steering e `BaseURL@serviceLocation` selecionado por `PATHWAY-PRIORITY`.
  - `TestDASHEngineMPDPatchRefresh`: refresh dinâmico via `PatchLocation`/`Patch` XML com operações aplicadas e feature/linha de resumo.
  - `TestStaticDASHThumbnails`: representações `image/jpeg` com `thumbnail_tile`, parse JPEG nativo, validação de dimensões, captura de `PreviewFrame`, tile 2x2 e metadata no JSON sem vazar bytes.
  - `TestParseImageMediaPlaylistAndMaster` / `TestHLSImagePlaylistPreview`: `EXT-X-IMAGE-STREAM-INF`, `EXT-X-IMAGES-ONLY`, `EXT-X-TILES` (RESOLUTION/LAYOUT/DURATION), sprite 2x2 gerado no teste, validação tile×layout e preview capturado.
  - `TestAnalyzeABRLadderValid` / `TestAnalyzeABRDetectsAnomalies` / `TestAnalyzeABRSingleRungAndAudioOnly` / `TestAnalyzeABRExtraHealthHDRAndFPS` / `TestEngineABRMock`: ladder válido, ordering/duplicatas/espaçamento/resolução/bitrate/codecs/GOP, saúde/HDR/FPS, ladder de áudio e integração HLS master.
  - `TestParseSubtitlePreviewFramesVTT` / `TestParseSubtitlePreviewFramesTTML` / `TestDASHEngineSubtitlePreview`: extração de cues WebVTT/TTML com tempos, tags removidas e previews de texto no engine DASH.
  - `TestPreviewImageRenderer` / `TestPreviewTextCueFrames` / `TestPreviewWebPDecode` / `TestPreviewTabLayoutAndKeys`: renderização truecolor/ASCII, fatiamento de sprite, frames de legenda, WebP, grids 4/2/1, paginação, autoplay, zoom e fallback sem bytes.
  - `TestMouseTabsButtonsAndLanding` / `TestMouseRowsAndPreview` / `TestMouseWheelAndLegacyEvents`: cliques em abas/botões/linhas/células, segundo clique abre modal, hover, wheel em listas/modais/preview e eventos legados; `TestGlossaryEntriesAndContexts` / `TestGlossaryHoverTooltips` / `TestGlossaryModalAndHelpTooltips` / `TestLandingGlossaryHover`: glossário, tooltips por hover/KPIs/cabeçalhos ABR, modal `i` e ajuda.
  - `TestLandingLogoResponsive` / `TestLandingAndEmptyDashboard`: logo pixel responsivo e todas as 7 abas sem overflow em 60×20..160×40.
  - `TestPathwayCloneSynthesis` / `TestDASHEnginePathwayClone`: síntese de `PATHWAY-CLONES` com `HOST`/`PARAMS`, seleção por `PATHWAY-PRIORITY` e propagação de query params a init/segmentos.
  - `TestApplyMPDPatchExtendedXPath`: XPath ampliado (`//`, `*`, múltiplos predicados, `last()`, `contains`/`starts-with`, atributos/texto, múltiplos nós).
  - `TestLCEVCSEIDetection` / `TestLCEVCSEISuppressesResolutionMismatch`: detecção de SEI LCEVC em H.264/HEVC e supressão do falso `resolution-mismatch`.
  - `TestWebMH264HEVCCodecPrivate`: parsing de `avcC`/`hvcC` em `CodecPrivate` WebM/Matroska.
  - `TestDeferOnRequestXLink` / `TestDASHEngineLazyOnRequestXLinkPeriod`: `onRequest` adiado (deferred) e resolução lazy na troca de período dinâmico.
  - `TestCENCDecryptionClearKey`, `TestCENCUnsupportedSchemeNote`, `TestDASHEngineClearKeyCENCDecryption`, `TestDASHEngineExplicitCENCKey`, `TestClearKeyContentProtectionParse`: aquisição ClearKey via `Laurl`, chave explícita, decriptação CENC AES-CTR + subsamples e análise de bitstream decriptado. `TestHLS_AES128Decryption` cobre AES-128-CBC HLS com chave da playlist; `TestHLS_SAMPLE_AES_FMP4` cobre SAMPLE-AES sample-level em fMP4; `TestSampleAESMPEGTS` e `TestHLS_SAMPLE_AES_TS` cobrem SAMPLE-AES em MPEG-TS (25 NALs de vídeo + 47 frames AAC, IV default de media sequence); `TestWebMH264HEVCCodecPrivate` cobre `avcC`/`hvcC` em WebM/Matroska; `TestCENC_Schemes_CBCS_CBC1_CENS` e `TestTencParseEncryptionModes` cobrem `cbcs`/`cbc1`/`cens`, pattern, IV constante/per-sample e `tenc`; `TestCENC_RealPackagerSchemes` e `TestDASHEngineRealPackagerSchemes` validam os quatro esquemas com vetores reais do Shaka Packager v3.9.3 (baseline claro idêntico); `TestLCEVCDualTrackLvcC` cobre `lvcC` v1 (fixture real + casos truncado/versão desconhecida); `TestMPDPatchProfileSelectors` formaliza/testa o perfil XPath.
- **Streams reais exercitados durante o desenvolvimento** (headless + TUI):
  - **Mux LL-HLS** (`stream.mux.com/v69RS...m3u8`): 6 variantes, `EXT-X-PART`, blocking reload, preload hints, áudio alternativo; 120–150 tarefas válidas em ~10 s, latência estimada ~6,3 s (PDT do stream + PART-HOLD-BACK), 100% válidos.
  - **DASH LL-DASH** (`skv`): 6 representações, 16 `moof`/segmento, resposta HTTP/2 sem `Content-Length`, 41 segmentos/47 tarefas válidas em 12 s, detecção de ATO=4,167 s, `availabilityTimeComplete=false`, UTCTiming HTTP-ISO (offset real de relógio ~-2,1 s corrigido).
  - **Akamai CMAF LL-DASH** (`cmafref.akamaized.net/.../out.mpd`): 8 representações, `UTCTiming` http-xsdate, ServiceDescription latency 3000 ms, 72 segmentos/80 tarefas válidas em 15 s, 33 downloads progressivos.
  - **DASH-IF livesim2**: `testpic_2s` (live por duração), `segtimeline_1` (SegmentTimeline com durações variáveis), `periods_60` (multi-período com troca durante o probe) — todos 100% válidos após correções no modelo de disponibilidade.
  - **DASH VOD e amostras oficiais dash.js** (`reference.dashif.org/dash.js/nightly/samples/`):
    - BBB 30fps / `bbb_with_multiple_tiled_thumbnails`: **13 variantes**, **35/35 tarefas válidas**, incluindo as **2 representações `image/jpeg` de thumbnails** validadas (1024×1152 `tile 10x20` e 2048×1152 `tile 8x8`); feature `Images / Thumbnails`, **2 sprites capturados em `previews`** (`Preview frames: 2 image frame(s) · 2 tiled thumbnail sprite(s)`, 264 frames de tile no Preview) e **ABR ladder 10 rungs, 0 warnings, score 98**.
    - Shaka **angel-one on-demand**: 24 variantes, **72/72 válidas**, 10 WebM VP9/Opus via Cues; codec VP9 completo extraído do `CodecPrivate` (`vp09.00.11.08.00.02.02.02.00 Profile 0@11` etc.).
    - Shaka **angel-one-widevine**: 26 variantes (fMP4 + WebM + WebVTT sidecar), **70/70 válidas**, 44 tarefas criptografadas, `Widevine/CENC` detectados, `SegmentBase`/`Single-segment BaseURL` ativos.
    - **Axprod v7-Clear**: 23 variantes, **69/69 válidas** (múltiplos áudios). **ClearKey**: 23 variantes; execução com `--insecure` adquiriu a chave via `clearkey:Laurl` e decriptou **762 amostras CENC**, **46/46 tarefas válidas**, health 100, `ClearKey keys` + `CENC decryption` ativos; **ABR ladder 10 rungs em 2 ladders (AVC/HEVC), 0 warnings, score 92**. **MultiDRM MultiKey MultiPeriod**: 54 variantes em 2 períodos, **162/162 válidas**, `PlayReady/Widevine/CENC` detectados.
    - **Legendas**: BBC TTML 7 variantes/21 tarefas válidas; Akamai WebVTT sidecar com BOM UTF-8 (`BaseURL` único sem SegmentTemplate/List/Base) 7 variantes/**19/19 válidas** (sidecar medido como `WebVTT`).
    - **Multiprograma/período**: `dash264/TestCases/5a/nomor/1.mpd` 8 variantes/**24/24 válidas**; SVTA 2053-1 beaconing 3 períodos, 10 variantes/**30/30 válidas**, `EventStream` com 1 evento; Sony 1a (arquivos `BaseURL` únicos) detectou divergência real declarada `mp4a.40.5` × bitstream `mp4a.40.2`.
    - **Criptografia CENC (vetores reais Shaka Packager v3.9.3)**: fixtures `cenc`/`cens`/`cbc1`/`cbcs` geradas do mesmo MP4 claro com `--enable_raw_key_encryption` (KID/chave/IV fixos); em todos os esquemas LiveProbe decriptou 24/24 amostras de vídeo (keyframe/B-frames/IDR e NALs idênticos ao baseline claro) e 48/48 de áudio; o `tenc` real reportou pattern `1:9` em `cens`/`cbcs` e IV constante em `cbcs`. `SAMPLE-AES` MPEG-TS: fixture TS válido (`0xDB`/`0xCF`) criptografado conforme Apple; LiveProbe decriptou 25 NALs de vídeo + 47 frames ADTS (72 amostras), idêntico ao TS claro, e o `fpsdecrypt v0.1.0` independente decriptou o mesmo fixture com as mesmas contagens.
    - **Codecs/containers**: HEVC DASH (`hevcjs`) 2 variantes/**6/6 válidas**; LCEVC dual track 3 variantes/**9/9 válidas**, `LCEVC Enhancement` (`lvc1 1920×1080 LCEVC Main L2 4:2:0 8-bit`), `lvcC` v1 e ABR 2 grupos score 98 validados; LCEVC SEI 2 variantes/**6/6 válidas**, **health 100/100, 0 warnings**, SEI LCEVC detectado (base 960×540 × declarada 1080p sem falso `resolution-mismatch`); áudio-only 1 variante/**3/3 válidas**; `#t=60` anchor 11 variantes/**33/33 válidas**.
    - **DASH-IF livesim2 dinâmico**: `ato_10` (LL-DASH, ATO 10 s) 12 válidas/0 falhas; `periods_60/continuous_1` (multi-período) 12 válidas; `scte35_2` (**`InbandEventStream` SCTE-35 + `emsg`** detectados) 12/12 válidas; `segtimeline_1/patch_60` (SegmentTimeline + **MPD Patch**) **3 patches aplicados (7–9 operações)**, 12/12 válidas, health 100; `startrel_-20/stoprel_6` (**dynamic→static** com HTTP 425 transitório e retry) **20/20 válidas, 0 falhas, health 100**; `steer_alpha,beta,gamma` (**ContentSteering** seleciona por `PATHWAY-PRIORITY` — `alpha`/`beta`/`gamma` conforme rotação TTL — e os segmentos usam o `cdn_*` selecionado; 14–20 tarefas válidas, health 100).
    - **Akamai CMAF LL-DASH** (`cmafref.akamaized.net/cmaf/live-ull/.../out.mpd`): 8 representações, **48/48 válidas em 8 s**, `availabilityTimeComplete=false`, ATO 1,981 s, latency target 3000 ms, 16 `Resync`, 13 tarefas streaming.
  - **HLS**: Apple `bipbop_adv_example_hevc` (32 variantes únicas — 54 `EXT-X-STREAM-INF` deduplicados por URI + renditions + **10 playlists de I-frame** baixadas com `BYTERANGE` — **95/95 tarefas válidas** em execução completa; amostragem recente 63/63 com **8 subtitle cues** capturados no Preview; **ABR 18 rungs em 2 ladders (h264/hevc), 0 warnings, score 95**, H.264/HEVC Main 10/AC-3/WebVTT), Big Buck Bunny ABR, `angel-one-hls` (fMP4 + WebVTT + múltiplos áudios), HEVC em MPEG-TS (`devoldemar`), MP3 em TS, AES-128 (`oceans_aes`), AES-256/CTR (`jvary` — segmentos e init decriptados, 25 fps), `start-delimiter`.
  - **LHLS real com `EXT-X-PREFETCH` (Kick / Amazon IVS)**: stream ao vivo público (`playback.live-video.net/...m3u8?token=...` obtido via API de canais da Kick; tokens expiram em poucos minutos): **15 variantes** (5 vídeo + 10 legendas WebVTT), **60/60 tarefas válidas em 8 s** (50 segmentos + **10 prefetches** baixados como `prefetch`), 0 falhas, 100/100 health, `LHLS Prefetch` e `Chunked Transfer` detectados, master refresh atualizando tokens sem duplicar variantes; segmento de legenda sem cues validado como WebVTT válido.
  - **LHLS real com `EXT-X-TWITCH-PREFETCH` (Twitch / Amazon IVS)**:
    - Canal `lulyfpps` (URL original do usuário): **5 variantes** (1080p60/720p60/480p30/360p30/160p30), **30/30 tarefas válidas em 8 s** (10 segmentos + **20 prefetches** Twitch), 0 falhas, 100/100 health, `LHLS Prefetch #EXT-X-TWITCH-PREFETCH` + `Chunked Transfer`, 18,1 MiB, TTFB p50 363,7 ms; tags `TWITCH-LIVE-SEQUENCE`/`ELAPSED-SECS`/`TOTAL-SECS` parseadas. A URL original expirou (HTTP 403) e um usher novo do mesmo canal não trouxe prefetch naquele momento (6 variantes, 24/24 válidas, metadados Twitch e `Chunked Transfer` ok).
    - Canal `tarik` (usher novo via GQL, `#EXT-X-TWITCH-PREFETCH` presente): **6 variantes**, **36–48/48 tarefas válidas em 8 s** (12–32 segmentos + **16–24 prefetches** Twitch), 0 falhas, `LHLS Prefetch #EXT-X-TWITCH-PREFETCH` + `Chunked Transfer`; em janelas com inserção de anúncio, o probe reporta divergências reais de codec/resolução/FPS entre o manifesto e o conteúdo do anúncio.
  - **LHLS `cinefy`**: a URL de exemplo original expirou durante o desenvolvimento (`HTTP 404 {"error":"Can not find channel"}`); o parser foi validado na playlist real capturada antes da expiração (7 segmentos + 2 prefetches) e o fluxo completo `EXT-X-PREFETCH`/`X-Prefetch`/chunked/retry foi validado ao vivo nos streams Kick/IVS e Twitch/IVS acima e no `TestLHLSMock`.
  - Algumas URLs Bitmovin retornaram `403 Access Denied` no ambiente de teste (restrição do CDN, não do parser).
- **TUI**: validada em `tmux` (140×38 e 120×34) e por testes automatizados de layout/interação: 7 abas, Preview com 4 frames simultâneos (cues de legenda reais do Apple e imagens/sprites sintéticos + WebP), ABR, modal/glossário/ajuda, cliques/hover/wheel simulados via mensagens Bubble Tea; harness `UI_PREVIEW_JSON` em 60×20..140×38 (abas e modos help/modal) sem estouro de largura/altura. A interação de mouse em si depende do terminal (SGR/X10); os handlers são cobertos por testes.
- **Carga**: ver destaque de performance acima (64 workers).

### Limitações intencionais

- Não é um player/decoder: a validade é estrutural/bitstream (containers, NALs/headers, blocos WebM, cabeçalhos de imagem, timestamps), não decodificação completa de imagem/som.
- Decriptação: HLS AES-128/256-CBC/CTR, `SAMPLE-AES` em MPEG-TS (H.264/HEVC, AAC/AC-3/E-AC-3) e em fMP4/CENC, e DASH ClearKey/CENC `cenc`/`cens`/`cbc1`/`cbcs` via `clearkey:Laurl` ou `--key` são suportados; Widevine/PlayReady/FairPlay, `SAMPLE-AES` em MPEG-TS com codecs fora dessa lista e DRM/ClearKey sem chave/licença não são decriptados (são detectados/reportados).
- WebM: VP9/AV1/H.264(`avcC`)/HEVC(`hvcC`) `CodecPrivate`, Vorbis/Opus headers, VP8 keyframe header e `Colour` são extraídos.
- `xlink` é resolvido para `Period`, `AdaptationSet`, `Representation` e `EventStream`; `onLoad` é imediato e `onRequest` é lazy (materializado para o período ativo/estático após a fase inicial e sob demanda na troca de período dinâmico); `EventStream@xlink` faz side-loading dos eventos.
- LCEVC: SEI (H.264/HEVC) e dual-track `lvc1`/`lvc2` são validados; `lvcC` v1 é parseado conforme ISO/IEC 14496-15 §13.3.3.2 (`configurationVersion`, profile/level, chroma/bit depth, `lengthSize`, dimensões de saída, flags `sc/gc/ai_in_stream` e arrays de NALs) e a resolução realçada é comparada à declarada; a camada de enhancement não é decodificada para reconstrução de imagem.
- `sidx` hierárquico é seguido até 4 níveis e orçamento de 8 MiB; `ContentSteering` é consultado, sintetiza `PATHWAY-CLONES` (`HOST`/`PARAMS`), usa `RELOAD-URI` e reporta TTL; MPD Patch implementa o perfil XPath usado por DASH-IF/amostras (não XPath 1.0 completo) e cai para MPD completo em caso de falha; LCEVC SEI é detectado em H.264/HEVC e suprime o falso `resolution-mismatch`; a camada de enhancement não é decodificada.
- Preview/TUI: a aba Preview renderiza imagens (JPEG/PNG/GIF/WebP), sprites fatiados (`thumbnail_tile` DASH e `EXT-X-TILES` HLS) e cues WebVTT/TTML como texto; não decodifica frames de vídeo H.264/HEVC/AV1/VP9 para pixels. Bytes de imagem ficam em memória e não são exportados no JSON; limites: 64 previews, 24 MiB total, 4 MiB por imagem, 12 cues por segmento de legenda.
- ABR: análise baseada nos metadados declarados e nos segmentos efetivamente baixados (amostragem padrão 3 em VOD); ladders paralelas por codec são validadas separadamente e um bitrate medido muito abaixo do declarado em amostra curta vira apenas `info` (`abr-bitrate-under`).
- HLS Content Steering (`EXT-X-CONTENT-STEERING`) ainda não é implementado; Image Playlists (`EXT-X-IMAGE-STREAM-INF`/`EXT-X-IMAGES-ONLY`/`EXT-X-TILES`) são suportadas com validação de sprite `tile×layout`.
- Em VOD, o comportamento padrão é amostrar 3 segmentos por variante para dar feedback rápido; use `--segments 0`/`--all` para baixar e analisar todos. Representações de segmento único (`BaseURL` sem SegmentTemplate/List/Base) baixam o arquivo inteiro, o que pode ser pesado em assets grandes.

---

## Licença

Uso livre para diagnóstico e testes internos.
