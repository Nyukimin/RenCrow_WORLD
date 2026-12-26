# WORLD から StoryPlayer へ渡す下書き参照

2026-12-26（JST）｜[実装基準 ad1ab84](https://github.com/Nyukimin/RenCrow_WORLD/commit/ad1ab841a1c2eec1e8f689db3214123d372e3276) ／ [R07](R07.md) ／ [IDの扱い](ID.md) ／ [WORLD v1.4 設計](implementation-spec-v1.4.md)

**目的**　同じ世界で書く小説、ドラマ、漫画動画、ゲーム、解説を、どの世界のどの時点に基づく案か追えるようにする。WORLD側は読取参照の作成だけを担当する。

後続エージェントは、作品制作なら [StoryPlayer の採否記録](https://github.com/Nyukimin/RenCrow_StoryPlayer/blob/main/docs/story-studio-decisions.md)、人物の描写なら [会話5機能の判断記録](https://github.com/Nyukimin/RenCrow_StoryPlayer/blob/main/docs/dialogue-decisions.md) を読む。制作工程の正本はStoryPlayer側に置き、ここには境界と接続試験だけを記す。

## 採用した境界と理由

| 採用した方法 | 理由と見送り事項 |
| --- | --- |
| 認可済みR07 Snapshot応答を標準入力で受ける | 既存の読取経路を利用できる。制作ツールにWORLDの認証情報や書込権限を持たせない。HTTP取得やアクセス許可の確認は呼び出し側が担当 |
| 指定した世界・Timeline・epochを完全一致で照合 | 同名の別世界や復元前後の取り違えを避ける。表示名、パス用変換ID、空白除去や正規化での代用を避け、正本のIDを使う |
| 参照はSnapshotのみ | R07のこの応答だけではイベント範囲・存在・権限・トランザクション境界を確定できない。未確認の履歴を足さない |
| WORLDの状態やActorの記憶を出力しない | 生の状態を原稿や外部モデル入力へ混ぜると、非公開情報と物語上の開示が混同される。必要な描写は別途許された範囲で用意する |
| 作品の伏線や本音、分岐をStoryPlayerに置く | 同じ世界の別作品を壊さない。CORE／CHARが所有する人格・経験と演技を分離する。ゲームの選択はローカルな再生状態として扱う |

## データの流れ

1. [story_reference.py](../tools/story_reference.py) は `world_id / timeline_id / timeline_epoch`、辞書型の `state`、符号なし64ビット範囲の整数 `state_seq` と小文字16進64桁の `state_hash` を検査する。生の `state` は返さない。
2. `format=world-draft/1`、3つのID、`state_seq`、`state_hash`、`from_event_seq`、`to_event_seq` の8項目だけを出力する。`from_event_seq = to_event_seq = state_seq` なので、後続イベントの範囲は空。参照自体も非公開で保管する。
3. [StoryPlayer の studio.reference](https://github.com/Nyukimin/RenCrow_StoryPlayer/blob/main/tools/studio/studio.py) が、整形した参照JSONのSHA-256を求める。初回に原稿 `world_ref` へこの指紋を固定し、以後は `--ref` で同じ参照と照合する。WORLDが報告する状態ハッシュと、参照全体の指紋は別物。ファイルの生バイトを直接ハッシュしない。
4. 参照が消えた、scopeが違う、epochが進んだ場合は停止する。元の参照と制作意図を確認し、意図的に別の時点を採る場合だけ別版で固定し直す。毎回指紋を作り直すと照合の意味が失われる。世界設定を使わない独立した作例は参照なしでも作れる。

**公開には不足する情報**　この処理はWORLD報告値の形式を確認する。状態からのハッシュ再計算、発行元の真正性・権限の証明、正式な `snapshot_id` と `world_spec_revision` の発行は行わない。指紋からIDや版を捏造しない。v1.4の公開用 WorldSourceBinding へ進む際は発行元の情報を取得し、実在・順序・fork・可視性を検査する。ツール実装から常駐サービスの稼働や207への配備は判断できない。

## 再現試験

Python 3.10以上。WORLDのルートから実行する。StoryPlayerは既定で隣の `RenCrow_StoryPlayer` を参照する。別の配置なら環境変数 `STORYPLAYER_ROOT` に指定する。実データや外部接続は不要。

```sh
set -eu
export STORYPLAYER_ROOT="${STORYPLAYER_ROOT:-../RenCrow_StoryPlayer}"
python3 tools/test_story_reference.py
python3 -m unittest discover -s "$STORYPLAYER_ROOT/tools/studio"
python3 - <<'PY'
import json, os, sys
from pathlib import Path
studio_dir = Path(os.environ["STORYPLAYER_ROOT"]) / "tools" / "studio"
sys.path[:0] = ["tools", str(studio_dir)]
from story_reference import project
from studio import reference, build
snapshot = dict(world_id="世界", timeline_id="T", timeline_epoch="E",
                state_seq=7, state_hash="a"*64, state={"secret":"DO_NOT_EXPORT"})
ref = project(snapshot, ("世界", "T", "E"))
book = json.loads((studio_dir / "dialogue_demo.json").read_text(encoding="utf8"))
book["world_ref"] = reference(ref)
files = build(book, ref)
assert "DO_NOT_EXPORT" not in str(files)
assert {"voice_cards.json", "dialogue_review.json", "story-long-write.md",
        "short-drama.md", "novel-to-game.md", "video-recap.md"} <= files.keys()
try:
    build(book, ref | {"timeline_epoch": "restored"})
except ValueError as exc:
    assert "WORLD reference" in str(exc)
else:
    raise AssertionError("epoch mismatch accepted")
print("WORLD to StoryPlayer draft OK")
PY
```

記録時点で WORLD 2件、StoryPlayer 15件と上記の模擬接続が成功。ここでの `state_hash` は形式検査用のダミー値。実際のAPI認証、モデル生成、映像化や本番運用の試験は含まない。
