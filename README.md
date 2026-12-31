# Mangytoons

Site para ler mangás, manhwas, manhuas e webtoons, com painel para publicar. Roda no [Tifaploy](https://github.com/davidkukert/tifaploy) e usa o [Tifaages](https://github.com/davidkukert/tifaages) para o login. Substitui o [rs-mangytoons](https://github.com/davidkukert/rs-mangytoons), sem trazer dados nem contas de lá.

## O que já faz

- **Leitura** em rolagem ou página a página, no sentido de cada obra, só para quem entrou na conta. Início, catálogo, busca, filtros e a página da obra são abertos a todos.
- **Biblioteca, progresso e histórico:** a pessoa volta na página em que parou ou segue para o próximo capítulo, e vê tudo o que já abriu.
- **Notas** de 1 a 5 estrelas, de quem abriu pelo menos um capítulo. A média aparece a partir de 5 notas.
- **Obras parecidas** no fim da página da obra e do último capítulo, por gênero, autor e leitores em comum.
- **Avisos** de capítulo novo e de resposta, no site e no celular.
- **Comentários** por capítulo, com respostas, aviso de spoiler e denúncia.
- **Listas** de obras, privadas ou públicas.
- **Grupos** de tradução, com página própria. A equipe publica capítulos nas obras liberadas para ela.
- **Marcadores** em cada capítulo: o grupo que traduziu e se a tradução usou IA.
- **Importação** dos dados e da capa de uma obra do MangaDex, com sinopse e gêneros em português. Não traz capítulos.
- **Envio em massa** de capítulos por `.zip`, `.cbz`, `.rar`, `.cbr`, `.7z`, `.cb7` ou `.tar`.
- **Edição em massa** de capítulos: grupo, marca de IA e publicação de todos os marcados.
- **Estatísticas** no painel, em 7, 30 ou 90 dias: o que é mais lido, quanto chega ao fim e onde as pessoas param. A equipe de um grupo vê só os capítulos dela.
- **Painel** em `/painel/`: obras, capítulos com data marcada, envio e ordem das páginas, grupos e denúncias.

Por enquanto não tem moedas, assinaturas, anúncios nem aplicativo Android.

## Quem pode o quê

Crie papéis com estas permissões no painel do Tifaages:

| Permissão | Libera |
| --- | --- |
| `catalogo:editar` | Obras, capítulos e grupos |
| `comentarios:moderar` | Denúncias, comentários, listas públicas e suspensões |

A equipe de um grupo não precisa de papel: quem edita o catálogo adiciona a pessoa pelo e-mail, em **Grupos**, depois que ela entrou no site uma vez. Uma mudança de papel no Tifaages chega ao painel em até 10 minutos. No site, uma conta bloqueada lá sai na visita seguinte à conferência, feita de hora em hora.

Quem está com a conta suspensa pela moderação não comenta, não muda o apelido e tem as listas públicas ocultas. Apagar os dados e voltar não tira a suspensão: o banco guarda um resumo do login, sem nome nem e-mail.

## Colocar em produção

O Tifaages já deve estar no ar. Abaixo, `mangytoons.com` é o domínio do site.

1. **Login.** No Tifaages, crie um tenant aberto a novos cadastros e o app. Prefira dar ao tenant um domínio próprio antes, porque trocar depois obriga a atualizar o app:

   ```sh
   T=$(docker ps -qf name=tifa-tifaages-[0-9])   # troque "tifaages" se o app tiver outro nome no Tifaploy
   docker exec $T /tifaages tenant create -slug mangytoons -name "Mangytoons" -open
   docker exec $T /tifaages client create -tenant mangytoons -name "Mangytoons" \
     -redirect https://mangytoons.com/entrar/retorno -logout-redirect https://mangytoons.com/
   ```

2. **Imagens.** No Cloudflare R2, crie um bucket e ligue a ele um domínio, como `img.mangytoons.com`, em **Settings, Custom Domains**. Crie um token de API com leitura e escrita só nesse bucket. Quem tem o endereço de uma imagem consegue abri-la, mesmo sem conta; os nomes são aleatórios, então as páginas de um rascunho não são encontradas por tentativa.

3. **Banco.** No Tifaploy, em **Bancos**, crie um PostgreSQL.

4. **Site.** No Tifaploy, crie o app com a imagem `ghcr.io/davidkukert/mangytoons-v2:latest`, porta `8080`, verificação de saúde em `/readyz`, sem volume e com o seu domínio. Ligue o banco ao app, o que grava `DATABASE_URL`, e defina:

   | Variável | Valor |
   | --- | --- |
   | `APP_URL` | `https://mangytoons.com` |
   | `OIDC_ISSUER`, `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET` | o que o passo 1 mostrou |
   | `S3_ENDPOINT` | `https://ID_DA_CONTA.r2.cloudflarestorage.com` |
   | `S3_BUCKET`, `S3_ACCESS_KEY`, `S3_SECRET_KEY` | do passo 2 |
   | `MEDIA_URL` | `https://` e o domínio que você ligou ao bucket no passo 2; se for outro, as imagens são gravadas, mas não aparecem |

5. **Acesso ao painel.** Crie a sua conta pelo **Entrar** do site e torne-a administradora do tenant, com o `T` do passo 1:

   ```sh
   docker exec $T /tifaages user admin -tenant mangytoons -email SEU_EMAIL
   ```

   No painel do Tifaages, cujo endereço o comando mostra, crie o papel com as permissões acima e dê a você mesmo. Depois saia do site, entre de novo e abra `https://mangytoons.com/painel/`.

**Deploy automático.** No Tifaploy, abra o app, aba **Deploy automático**, e copie o endereço do **Webhook**. No GitHub, em **Settings, Secrets and variables, Actions**, salve-o como o secret `TIFAPLOY_HOOK`. A cada mudança na `main`, depois dos testes e da imagem pronta, o GitHub pede ao Tifaploy que publique a `latest`. O endereço vale como senha. Sem o secret, o deploy continua manual.

**Cloudflare.** O proxy pode ficar ligado no site e nas imagens, com SSL em **Full (strict)**. O site manda não guardar as páginas em cache e guardar as imagens e os arquivos estáticos por um ano; não crie uma regra de "Cache Everything" no domínio do site, porque ela misturaria páginas de pessoas diferentes.

**Sem R2:** defina `MEDIA_DIR=/dados` no lugar de `MEDIA_URL` e das variáveis `S3_`, com um volume em `/dados`. As imagens passam pela VPS, entram no backup do Tifaploy, e o app para por alguns segundos a cada deploy. A pasta precisa aceitar escrita do usuário 65532.

**Formato das imagens.** Tudo o que entra em JPEG ou PNG vira WebP, na menor versão sem diferença visível para o original; a em preto e branco costuma ficar idêntica. Um WebP só é refeito se encolher pelo menos um quarto. O arquivo original não é guardado. Os metadados, como autor e local, saem. A conversão é feita uma por vez e, com páginas comuns, usa cerca de 500 MB de memória por alguns segundos; no limite de 24 megapixels, ou de 12 quando a imagem tem 16 bits por cor, perto de 1 GB. Acima de 8 megapixels não há compressão sem perda, e a transparência vira fundo branco. Deixe essa folga se limitar a memória do app no Tifaploy.

**Envio em massa.** O navegador abre o arquivo e manda uma página por vez, então o limite de tamanho do Cloudflare não pesa e nada é descompactado na VPS. Em troca, a aba precisa ficar aberta até o fim. Se o envio parar, escolha o mesmo arquivo de novo, no mesmo navegador: o que já entrou é pulado e o capítulo incompleto é refeito. `.rar`, `.7z` e `.tar` vão até 1 GB; `.zip` e `.cbz` não têm limite próprio.

**Importação.** Usa a API do [MangaDex](https://api.mangadex.org/docs/), sem cadastro. Eles exigem crédito, que o site mostra na página da obra, e proíbem o uso em site com anúncios ou serviço pago. Antes de ter um dos dois, troque a fonte em `internal/source`.

**Contagem de leituras.** Cada pessoa conta uma vez por dia em cada capítulo. Para isso, o banco marca quem já contou no dia e apaga a marca depois que ele termina; o que fica são totais por capítulo e dia, sem dizer quem leu.

**Avisos no celular.** Usam o serviço de push de cada navegador, sem cadastro nem custo. A chave que identifica o site é criada na primeira vez e fica no banco: se ela se perder, todos precisam ligar os avisos de novo. O servidor precisa de saída para `fcm.googleapis.com`, `jmt17.google.com`, `updates.push.services.mozilla.com`, `*.push.apple.com` e `*.notify.windows.com`.

**Tradução dos títulos e das sinopses (opcional).** Na importação, o título é traduzido e o original vira o primeiro dos outros títulos. O endereço da obra continua com o original. Muitas obras do MangaDex já têm sinopse em português. As outras são traduzidas pelo [Workers AI](https://developers.cloudflare.com/workers-ai/platform/pricing/) do Cloudflare, na mesma conta do R2. A cota grátis, de 10 mil neurônios por dia, dá para centenas de obras. Passando dela, o plano grátis do Workers recusa até o dia seguinte; o plano pago cobra US$ 0,011 a cada mil neurônios.

No painel do Cloudflare, abra **Workers AI**, **Use REST API**, **Create a Workers AI API Token**, e ponha o token no app como `CLOUDFLARE_AI_TOKEN`. Se as imagens não estiverem no R2, defina também `CLOUDFLARE_ACCOUNT_ID`.

**Limites.** Cada conta abre até 300 capítulos por hora, faz até 20 denúncias por hora e envia até 10 avisos de teste a cada 10 minutos. Quem edita o catálogo não tem o limite de capítulos. A conta fica na memória e recomeça a cada deploy.

**Backup.** O do Tifaploy copia o banco. As imagens ficam só no R2.

Trocar o `OIDC_CLIENT_SECRET` faz a equipe entrar de novo. As migrações rodam ao iniciar, com a versão anterior ainda no ar, então não podem quebrar o código dela.

## Desenvolver

Precisa de Go 1.27, Bun, Docker e um Tifaages local, como explica o README dele. Crie o app no tenant com `-redirect http://localhost:8090/entrar/retorno -logout-redirect http://localhost:8090/`.

```sh
export GOFLAGS=-tags=nodynamic                # sempre a mesma libwebp, a que vai em produção
docker compose up -d
cp .env.example .env                          # preencha o OIDC_
(cd panel && bun install && bun run build)    # gera panel.js, unpack.js e libarchive.wasm em internal/web/static
. ./.env && go run ./cmd/mangytoons demo      # obras de exemplo
go run ./cmd/mangytoons
MANGYTOONS_TEST_DATABASE_URL=$DATABASE_URL go test ./...
(cd panel && bun test)
```

Sem a variável, os testes que usam banco são pulados.

| Pasta | Conteúdo |
| --- | --- |
| `internal/web` | Páginas do leitor, em HTML pronto no servidor, e a API do painel |
| `internal/store` | PostgreSQL e migrações |
| `internal/auth` | Login pelo Tifaages |
| `internal/media` | Conversão para WebP e imagens no R2 ou em pasta |
| `internal/source` | Leitura do MangaDex |
| `internal/translate` | Tradução pelo Workers AI |
| `panel` | Painel, em React e TypeScript |
