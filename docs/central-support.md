# central-support: provisionar o Suporte Central

`cmd/central-support` aplica, num banco **SQLite** do RD Panel, o estado de
`supportsetup.DefaultSpec()`:

- grupo de usuários **Suporte Central** (visibilidade `self`, sem links públicos);
- usuários `amaury`, `lucas`, `jair`, `matheus` (papel `user`, nesse grupo), com senha
  aleatória quando são criados;
- uma regra `allow` por grupo de dispositivos **Cibox**, **MEDAL** e **Cross**
  (`Suporte Central → <grupo>`), reusando o papel de controle `suporte`. Sem curinga:
  cada regra tem grupo de usuários e grupo de dispositivos. A prioridade é 130 ou, se
  maior, logo depois de toda regra `deny` que possa valer para esses técnicos, então os
  bloqueios existentes continuam vencendo;
- `david` (nome exato), se existir: desativado e com todos os tokens revogados.

Garantias:

- **Simulação por padrão**; `--apply` grava tudo numa transação só (nada é gravado se algo falhar).
- Nada existente é alterado: regras atuais ficam como estão (conferido dentro da
  transação), senha de usuário existente é preservada. Recusa (sem gravar) quando um
  técnico já existe como admin, desativado ou fora do grupo, quando o grupo existe com
  outra visibilidade ou com links públicos, quando falta o papel ou um grupo de
  dispositivos, quando já há regra do grupo com outro papel ou desativada, ou quando
  `david` é admin ou está grafado de outro jeito.
- Senhas só no `--credentials-file` (formato `usuario<TAB>senha`) e, no banco, só o hash
  argon2id. Nada secreto vai para a saída.
- O arquivo é criado de forma exclusiva com `0600`, em diretório `0700` (criado se faltar;
  recusado se for acessível a outros), **antes** da transação. Arquivo existente nunca é
  sobrescrito: se tem senha para todos os usuários a criar, é reutilizado (repetir depois
  de uma falha não perde credenciais); senão, a execução para sem gravar nada.
- Executar de novo é seguro: sem diferença, nada é gravado.

## Build

Binário estático (sem CGO), com Go no Docker:

```sh
docker run --rm -v "$PWD":/src -w /src -e CGO_ENABLED=0 golang:1.26 \
  go build -trimpath -o bin/central-support ./cmd/central-support
```

## Uso

Na máquina/contêiner do painel, com as mesmas variáveis `RDPANEL_*` (ou `--db`):

```sh
central-support --db /data/rdpanel.db                       # simulação
central-support --db /data/rdpanel.db --apply \
  --credentials-file /root/suporte-central/tecnicos.txt     # aplica
```

Saída `0` = ok, `1` = precondição/erro (nada gravado), `2` = uso incorreto. Faça backup
do banco antes do `--apply`. Entregue as senhas e apague o arquivo de credenciais.
