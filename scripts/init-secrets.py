#!/usr/bin/env python3
"""Create protected local secret files without printing their contents."""
import argparse
import hashlib
import os
from pathlib import Path
import secrets


def valid_bot_token(token: str) -> bool:
    if not token or any(ch.isspace() for ch in token) or ':' not in token:
        return False
    bot_id, secret = token.split(':', 1)
    return bot_id.isdigit() and int(bot_id) > 0 and len(secret) > 0


def write_secret(path: Path, value: str) -> None:
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o444)
    try:
        with os.fdopen(fd, 'w') as handle:
            handle.write(value.rstrip('\n') + '\n')
        os.chmod(path, 0o444)
    except Exception:
        try:
            path.unlink()
        except OSError:
            pass
        raise


parser = argparse.ArgumentParser()
parser.add_argument('--development', action='store_true', help='Use an invalid synthetic Telegram token for local tests')
parser.add_argument('--directory', default='.secrets')
parser.add_argument('--add-encryption-key', action='store_true', help='Add only a missing encryption key to an existing secret directory')
args = parser.parse_args()
root = Path(args.directory)
root.mkdir(mode=0o700, parents=True, exist_ok=True)
os.chmod(root, 0o700)
if args.add_encryption_key:
    path = root / 'data_encryption_key'
    try:
        write_secret(path, secrets.token_hex(32))
    except FileExistsError:
        parser.error('encryption key already exists; refusing to replace it')
    print(f'Created missing encryption key in {root}; credential was not printed.')
    raise SystemExit(0)
if any(root.iterdir()):
    parser.error('secret directory is not empty; refusing to replace existing credentials')
token = os.environ.get('BOT_TOKEN', '').strip()
if args.development:
    token = '1:LOCAL_DEVELOPMENT_INVALID_TOKEN'
if not valid_bot_token(token):
    parser.error('provide a valid BOT_TOKEN (<positive_bot_id>:<secret>) environment variable, or --development for isolated local tests')
app_password = secrets.token_hex(32)
migrator_password = secrets.token_hex(32)
redis_password = secrets.token_hex(32)
files = {
    'postgres_password': secrets.token_hex(32),
    'app_password': app_password,
    'migrator_password': migrator_password,
    'database_url': f'postgres://tgm_app:{app_password}@postgres:5432/tgm?sslmode=disable',
    'migration_database_url': f'postgres://tgm_migrator:{migrator_password}@postgres:5432/tgm?sslmode=disable',
    'redis_password': redis_password,
    'bot_token': token,
    'webhook_secret': secrets.token_urlsafe(32),
    'data_encryption_key': secrets.token_hex(32),
    'redis.acl': 'user default off\nuser tgm on #' + hashlib.sha256(redis_password.encode()).hexdigest() + ' ~tgm:* ~tgm:v1:global_filter:* &tgm:* &tgm:v1:global_filter:changed -@all +ping +get +set +del +exists +incr +incrby +pexpire +expire +pttl +ttl +eval +evalsha +script|load +script|exists +publish +subscribe +unsubscribe +psubscribe +punsubscribe +info +client|setname +client|setinfo +hello +auth +quit +select +multi +exec +discard +watch +unwatch +time +zscore +zadd +zcard +zrange +zrem +zremrangebyscore +hgetall +hget +hset +hdel +hsetnx +sadd +scard +sismember +smembers +srem +scan',
}
for name, value in files.items():
    write_secret(root / name, value)
print(f'Created {len(files)} secret files in {root}; credentials were not printed. Parent directory mode is 0700.')

