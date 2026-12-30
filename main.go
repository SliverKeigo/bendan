package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/sxyazi/bendan/commands"
	"github.com/sxyazi/bendan/learning"
	"github.com/sxyazi/bendan/platform/onebot"
	"github.com/sxyazi/bendan/storage/eventstore"
	"github.com/sxyazi/bendan/utils"
)

func main() {
	endpoint := utils.Config("onebot_ws_url")
	if endpoint == "" {
		log.Fatal("onebot_ws_url is required")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	bot := onebot.NewClient(endpoint, utils.Config("onebot_access_token"))
	commands.Bot = bot

	if databaseURL := utils.Config("bendan_database_url"); databaseURL != "" {
		store, err := eventstore.New(ctx, databaseURL)
		if err != nil {
			log.Printf("automatic reply event storage disabled error=%v", err)
		} else {
			defer store.Close()
			commands.SetAutomaticReplyRecorder(store, utils.Config("bendan_event_hash_salt"))
			go store.Run(ctx)
			log.Printf("automatic reply event storage enabled")
		}

		lcStore, err := learning.NewPostgresStore(ctx, databaseURL)
		if err != nil {
			log.Printf("group chat learning disabled error=%v", err)
		} else {
			defer lcStore.Close()
			mediaDir := utils.Config("learning_media_dir")
			if mediaDir == "" {
				mediaDir = "./data/learning_media"
			}
			mediaStore, mediaErr := learning.NewMediaStore(mediaDir)
			if mediaErr != nil {
				log.Printf("learning meme media cache disabled dir=%q error=%v", mediaDir, mediaErr)
			}
			tok, tokErr := learning.NewTokenizer(nil)
			if tokErr != nil {
				log.Printf("learning gse tokenizer failed error=%v", tokErr)
			} else {
				engine, engErr := learning.NewEngine(ctx, lcStore, mediaStore, tok, commands.IsHushed)
				if engErr != nil {
					log.Printf("group chat learning init failed error=%v", engErr)
				} else {
					if aiClient := learning.NewAIClient(learning.AIConfig{
						SidecarURL:  utils.Config("learning_ai_url"),
						VisionURL:   utils.Config("learning_vision_url"),
						VisionModel: utils.Config("learning_vision_model"),
					}); aiClient != nil {
						engine.SetAIClient(aiClient)
						log.Printf("learning ai sidecar enabled embed=%v ocr=%v vision=%v",
							aiClient.HasEmbedding(), aiClient.HasOCR(), aiClient.HasVision())
					}
					commands.SetLearningEngine(engine)
					go engine.RunBackground(ctx, bot)
					log.Printf("group chat learning enabled media_dir=%q", mediaStore.Dir())

					go learning.StartWebServer(ctx, engine, bot, learning.WebConfig{
						Addr:     utils.Config("learning_web_addr"),
						Username: utils.Config("learning_web_username"),
						Password: utils.Config("learning_web_password"),
						Secret:   utils.Config("learning_web_secret"),
					})
				}
			}
		}
	} else {
		log.Printf("automatic reply event storage and group chat learning disabled reason=database_url_empty")
	}

	lexiconPath, _, zh, latin := commands.ActionLexiconStatus()
	log.Printf("starting Bendan onebot_ws_url=%q action_lexicon_path=%q zh=%d latin=%d", endpoint, lexiconPath, zh, latin)
	go commands.WatchActionLexicon(ctx, time.Second)
	if err := bot.Run(ctx, commands.Handle); err != nil {
		log.Fatal(err)
	}
}
