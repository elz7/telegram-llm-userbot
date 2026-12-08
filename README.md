# Telegram LLM userbot

# Requirements
Go<br>
llama-server

# Install
```bash
$ git clone https://github.com/elz7/telegram-llm-userbot.git
$ cd telegram-llm-userbot
```

On 1st terminal window
```bash
$ cd llm-runtime
$ go run .
```

on 2nd terminal window
```bash
$ cd userbot
$ go run .
```

Before not forget to put .gguf models inside ***llm-runtime/models*** folder and your tdata inside ***userbot/accounts***
