# CrowMakes DriverPilot

**Uma placa, uma aplicação portátil.** Esta versão destina-se exclusivamente à **MSI PRO Z790-A MAX WIFI** com **Windows 11 x64**. Compara os drivers instalados com os publicados pela MSI, consulta a gráfica dedicada e prepara uma pen para o M-FLASH. Não instala o MSI Center, não adiciona serviços nem arranca com o Windows.

Projeto iniciado por **Tiago · [1987ODIN](https://github.com/1987ODIN) / CrowMakes**. O código original está sob [licença MIT](LICENSE). Podes modificar, redistribuir e publicar a tua versão, mantendo o aviso de autoria e a licença. Os componentes de terceiros mantêm as [respetivas licenças](THIRD_PARTY.txt).

**Estado da versão 0.1.2** — experimental. Testes com catálogos, arquivos e dispositivos simulados. A gravação da BIOS fica sempre a cargo do utilizador no M-FLASH. Faltam ensaios de instalação na placa física.

## Novidades da versão 0.1.2

- **Marcar atualizações** (tecla **A**) seleciona todos os drivers elegíveis, incluindo os opcionais. Revê a lista antes de confirmar. Podes desmarcar qualquer linha.
- O número em **Só transferir** conta todos os pacotes escolhidos. O número em **Instalar** conta apenas os drivers elegíveis. Se marcares o GNA, o Serial IO e um Chipset com «Ver pacote», por exemplo, a aplicação pode transferir os três e instalar os dois primeiros. A caixa de confirmação separa os dois grupos.
- Até três transferências decorrem em paralelo. Os pacotes grandes são processados um de cada vez. A instalação avança por ordem, com a rede no fim. Um pacote que falhe fica de fora e os restantes continuam. A coluna **Operação** acompanha cada linha. «Transferido» indica que os ficheiros estão preparados. «Confirmado» indica que foi possível ler a versão ativa após o pedido de instalação.
- **Abrir pasta** (tecla **P**) mostra os ficheiros. O DriverPilot conserva o ZIP dos drivers MSI. Se voltares a pedir o mesmo pacote, verifica de novo o SHA-256 indicado pela MSI antes de extrair uma cópia nova. Em volumes sem suporte para ligações físicas, o ZIP fica junto da subpasta MSI e pode ser necessária uma nova transferência. A BIOS não usa esta função.
- Quando a ligação a download.msi.com falha, a aplicação tenta obter o mesmo ficheiro em download-2.msi.com. Mantém a verificação de integridade do catálogo original. Um erro de DNS indica que o Windows não localizou o servidor. Usa **R** para ver o resultado e tenta novamente quando houver ligação.

## Novidades da versão 0.1.1

- A aplicação prepara todos os pacotes escolhidos antes de iniciar as instalações. Deixa Ethernet e Wi-Fi para o fim. Uma falha de ligação admite duas novas tentativas. Uma falha de integridade interrompe o pacote afetado.
- O programa volta a consultar a versão da rede no Windows. Se o Windows devolver [259](https://learn.microsoft.com/pt-pt/windows-hardware/drivers/devtest/pnputil-return-values) e a versão continuar por confirmar, a aplicação explica o motivo e evita repetir o mesmo pedido na sessão. Não força a troca de driver.
- Cada operação abre um ficheiro de texto com o resultado. Na janela do DriverPilot, **R** abre o relatório por componente com a última operação da sessão e **F5** atualiza a lista. No leitor de texto podes selecionar e copiar as mensagens.
- O separador **Hardware** apresenta a placa, o processador, a versão e data da BIOS, o sistema e os módulos de RAM. Os dados vêm do Windows e do SMBIOS. Um campo pode ficar vazio. A velocidade corresponde à configuração comunicada pelo sistema, sem medição em tempo real nem leitura direta do SPD.
- O Serial IO pode abranger vários controladores. O programa mostra a versão mais antiga reconhecida, procura os ficheiros compatíveis e pede autorização por INF distinto. Os dispositivos desativados que o Windows identifica com código 22 ficam bloqueados.

## Usar

1. Obtém o ZIP **CrowMakes-DriverPilot-Windows-x64** em [Actions](https://github.com/1987ODIN/CrowMakes-DriverPilot/actions/workflows/windows.yml), na secção **Artifacts** de uma execução concluída com êxito. O GitHub pode pedir início de sessão. Extrai o ZIP da aplicação e abre **CrowMakes-DriverPilot.exe** numa pasta com permissão de escrita. Para criar o executável a partir do código, consulta «Compilar» abaixo.
2. A verificação começa automaticamente. Confirma o modelo no topo da janela. A aplicação consulta os fabricantes por HTTPS. Não envia o inventário completo nem os números de série. As consultas da gráfica incluem o modelo ou o identificador de produto necessário para obter o pacote.
3. Marca os drivers pretendidos. **Só transferir** verifica e extrai os pacotes. **Instalar** pede confirmação, transfere os ficheiros, verifica a compatibilidade e solicita a instalação ao Windows. O Windows pode pedir autorização por driver. Guarda o trabalho antes de avançar. A rede ou o ecrã podem desligar-se por breves instantes.
4. Usa **Verificar agora** para confirmar as versões, especialmente após um reinício. **Relatório** cria um TXT local com os resultados. Os pacotes e os relatórios ficam em **DriverPilot-Dados**, junto ao programa ou em Transferências se a pasta não permitir escrita. Podes apagar essa pasta após a utilização. Não publiques relatórios pessoais no repositório.

O executável de teste não tem assinatura de distribuição. Podes rever o código e compilá-lo localmente. Mantém as proteções do Windows ativas.

| Estado | O que fazer |
| --- | --- |
| Disponível ou Em falta | Confirma o componente e marca-o se o quiseres atualizar. Nenhum pacote vem selecionado. |
| Mesma versão ou Manter | O driver local é igual ou superior ao publicado. |
| Ver pacote | Só permite transferir. A versão da aplicação pode não ser comparável com a versão do dispositivo. |
| Opcional | Existe uma versão mais recente do Intel GNA. Podes manter a atual. |
| Desativado | O Windows assinalou o dispositivo como desativado. |
| Windows manteve | Sem troca confirmada após o código 259. Consulta o resultado antes de tentar outra vez. |
| Não detetado | A MSI lista o componente, mas a aplicação não conseguiu confirmar que está ativo. |
| Verificar INF | A versão comercial não está disponível. O controlador só é aceite se o INF for compatível e mais recente. |
| Referência ou Ver no site | A consulta online falhou ou a correspondência é incerta. Não há instalação automática a partir de dados antigos. |

## O que está incluído

- **Motherboard** — Ethernet Intel I225/I226, Wi-Fi e Bluetooth Qualcomm NCM865, Realtek USB Audio, Intel UHD, Serial IO, GNA, Dynamic Tuning, Management Engine e Chipset. O programa lê o catálogo do modelo e verifica o SHA-256 do ZIP. Os instaladores Intel reconhecidos exigem assinatura válida e confirmação adicional. O driver Management Engine é distinto do firmware ME.
- **Gráfica dedicada** — consulta automática de NVIDIA GeForce de secretária (Game Ready WHQL) ou AMD Radeon RX de secretária reconhecida (WHQL). Exige correspondência de modelo e assinatura do fabricante. Lê o pacote como um arquivo 7z e extrai só a pasta de vídeo. Não executa o instalador gráfico, não instala a NVIDIA App ou a interface Adrenalin e não remove aplicações existentes. O painel de controlo, áudio HDMI, PhysX e ferramentas de gravação não fazem parte deste fluxo. O Windows poderá gerir aplicações associadas ao dispositivo por iniciativa própria.
- **Compatibilidade** — para instalação por INF, verifica a classe, o identificador de hardware, a versão e o catálogo assinado. O Windows decide o driver aplicável através do PnPUtil. Um pacote aceite pelo Windows não é considerado ativo até nova leitura da versão. Se o formato mudar ou houver vários candidatos equivalentes, o processo para. A correspondência abrange uma gráfica por fabricante.
- **Exclusões** — sem atualização de firmware a partir do Windows, sem instalação automática de RST/RAID/VMD, sem formatação de discos, sem reinício automático do DriverPilot, sem telemetria nem tarefas agendadas. Os sites dos fabricantes podem limitar pedidos ou mudar de formato. Não se usam espelhos de terceiros.

## BIOS e pen USB

A aplicação procura uma **versão estável** do ramo **7E07vM**. Só permite preparar a pen se reconhecer a versão atual e conseguir confirmar uma versão nova no catálogo do modelo. Uma versão beta desconhecida, outra variante da placa ou uma falha de ligação interrompem a preparação.

1. Confirma o [manual do modelo](https://download.msi.com/archive/mnu_exe/mb/PROZ790-AMAXWIFI_EN.pdf#page=55) e as [notas da versão MSI](https://www.msi.com/Motherboard/PRO-Z790-A-MAX-WIFI/support#bios). Se usares BitLocker, guarda a [chave de recuperação](https://support.microsoft.com/pt-pt/windows/security/encryption/find-your-bitlocker-recovery-key) onde a possas consultar fora desse PC.
2. Insere uma pen USB removível já formatada em **FAT32**, com pelo menos 160 MB livres. Abre **BIOS e pen USB**, carrega em **Procurar pen**, confirma a letra e a capacidade e escolhe **Preparar pen para M-FLASH**. A aplicação não apaga o conteúdo existente. Se já existir uma pasta com o mesmo nome, a cópia para.
3. O programa volta a conferir a placa e a pen, valida o SHA-256 do ZIP, identifica a imagem do ramo certo e verifica a cópia na pen. Deixa a pen ligada, reinicia e prime **Delete** para entrar na BIOS. Abre **M-FLASH** e escolhe a imagem dentro da pasta indicada. Confirma novamente o modelo. Durante a atualização não retires a pen nem interrompas a alimentação.
4. Para este método basta uma pen de dados. Não é necessário criar um setor de arranque. O nome **MSI.ROM** pertence ao método separado Flash BIOS Button. Segue o [guia oficial de M-FLASH](https://www.msi.com/support/technical_details/MB_BIOS_Update).

## Fazer uma versão para outra motherboard

Faz um **fork** deste repositório e cria uma versão específica para a tua placa. Mantém a regra de um único modelo por compilação. O identificador interno MS-7E07, por si só, não identifica a variante.

Podes copiar este pedido para o ChatGPT e preencher os campos entre parênteses retos.

> Usa o meu fork de CrowMakes-DriverPilot como ponto de partida. A minha motherboard é [marca, modelo completo, revisão e variante]. Uso [versão do Windows e arquitetura]. A página oficial dos drivers é [URL], a da BIOS é [URL] e o manual da placa está em [URL]. Faz uma versão apenas para esta motherboard. Substitui os identificadores SMBIOS, filtros de hardware, ligações, catálogos de teste e validações de firmware. Confirma no manual o método de atualização, o sistema de ficheiros e o nome original da imagem. Desativa a preparação da pen se alguma regra for incerta. Não reutilizes imagens nem regras de BIOS da Z790. Mantém a instalação por confirmação, a licença MIT e os créditos de 1987ODIN / CrowMakes. Testa também placas de nome semelhante, versões beta e ficheiros inválidos antes de compilar.

Em **catalog.go** estão a identidade da placa e as fontes. Em **bios.go** estão o ramo, os formatos de versão e a validação da imagem. Substitui também **msi-sample.json**, as instruções da interface, os exemplos e os testes. Não basta mudar o nome na janela.

## Compilar

Com [Go](https://go.dev/dl/) 1.25.5 ou mais recente para Windows x64, executa **compilar.cmd** na pasta do código. O script verifica as dependências e executa os testes antes da compilação. Não precisas do Go para usar o executável pronto.

Para compilar pelo PowerShell, abre a pasta do projeto e executa os comandos seguintes.

~~~powershell
go mod download
go mod verify
go test ./...
go vet ./...
go build -trimpath -ldflags="-s -w -H=windowsgui" -o CrowMakes-DriverPilot.exe .
~~~

Os testes normais usam dados simulados. A verificação do Windows no GitHub lê apenas os dispositivos da máquina de teste, valida a sintaxe dos scripts e abre a janela. Os testes de integração usam modelos de exemplo. No GitHub consultam os catálogos oficiais e verificam em pastas temporárias os pacotes Ethernet, Serial IO e GNA e a imagem da BIOS. Não executam instaladores nem escrevem em pens. O teste de seleção mista usa quatro pacotes reais da MSI, verifica os ZIP e os INF e simula apenas os pedidos de instalação. Os testes opcionais identificam os serviços indisponíveis. O teste opcional de pacotes gráficos transfere vários GB para uma pasta temporária e verifica os ficheiros sem os executar. Para o pedir, usa a variável de ambiente DRIVERPILOT_CHECK_GRAPHICS=1 nos testes de Windows ou inclui [check-video] na mensagem de um commit em main.

## Referências

- [MSI PRO Z790-A MAX WIFI](https://www.msi.com/Motherboard/PRO-Z790-A-MAX-WIFI/support#driver) e [Microsoft PnPUtil](https://learn.microsoft.com/windows-hardware/drivers/devtest/pnputil-command-syntax).
- [NVIDIA GeForce](https://www.nvidia.com/en-us/geforce/drivers/) e [AMD Radeon](https://www.amd.com/en/support/download/drivers.html).
- Projetos estudados para compreender as alternativas e o formato dos catálogos públicos — [WinDriverIndex](https://github.com/dtucny/WinDriverIndex), [WdiCheck](https://github.com/dtucny/WdiCheck), [TinyNvidiaUpdateChecker](https://github.com/HawaiiBeach/TinyNvidiaUpdateChecker), [Warchief Driver Updater](https://github.com/dontshome/Warchief-Driver-Updater) e [Snappy Driver Installer Origin](https://www.snappy-driver-installer.org/). O DriverPilot tem implementação própria, sem incorporar as aplicações destes projetos.

Os nomes comerciais pertencem aos respetivos fabricantes. O repositório não distribui drivers ou imagens de BIOS.
