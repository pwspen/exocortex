# Project commands that exo, agents and you run the same way. See docs/recipes.md.

# Serve exo's read-only snapshot preview on $HOST:$PORT. exo sets both and runs this per chat; by hand: PORT=8000 HOST=127.0.0.1 just preview
preview:
    make && EXO_LISTEN=${HOST:-127.0.0.1}:$PORT exec ./exo preview serve
