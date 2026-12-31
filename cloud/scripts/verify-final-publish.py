#!/usr/bin/env python3
import argparse, json, pathlib, re, sys, urllib.request

UUID_RE = re.compile(r"^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$")


def load_json(path):
    with open(path, 'r', encoding='utf-8') as f:
        return json.load(f)


def find_match_id(value):
    if isinstance(value, dict):
        # Prefer explicit matchId. A generic id is accepted only if it looks like a UUID.
        for key in ('matchId', 'matchID', 'match_id'):
            v=value.get(key)
            if isinstance(v,str) and UUID_RE.match(v.strip()):
                return v.strip()
        v=value.get('id')
        if isinstance(v,str) and UUID_RE.match(v.strip()):
            return v.strip()
        for v in value.values():
            hit=find_match_id(v)
            if hit:
                return hit
    elif isinstance(value, list):
        for v in value:
            hit=find_match_id(v)
            if hit:
                return hit
    return ''


def public_build_info(url):
    if not url:
        return None
    u=url.rstrip('/')+'/build-info.json?finalschutz=1'
    try:
        req=urllib.request.Request(u, headers={'User-Agent':'autodarts-liga-finalschutz/0.11.5','Cache-Control':'no-cache'})
        with urllib.request.urlopen(req, timeout=8) as r:
            if r.status != 200:
                return None
            return json.loads(r.read().decode('utf-8'))
    except Exception:
        return None


def public_final_count_from_html(url):
    if not url:
        return None
    try:
        req=urllib.request.Request(url.rstrip('/')+'/?finalschutz=1', headers={'User-Agent':'autodarts-liga-finalschutz/0.11.5','Cache-Control':'no-cache'})
        with urllib.request.urlopen(req, timeout=8) as r:
            text=r.read().decode('utf-8','replace')
        vals=[int(x) for x in re.findall(r'([0-5])\s*/\s*5\s*Finalspiele', text)]
        return max(vals) if vals else None
    except Exception:
        return None


def main():
    ap=argparse.ArgumentParser()
    ap.add_argument('data_dir')
    ap.add_argument('html')
    ap.add_argument('meta_out')
    ap.add_argument('--public-url', default='')
    args=ap.parse_args()

    data=pathlib.Path(args.data_dir)
    html_path=pathlib.Path(args.html)
    reg_path=data/'Seasons.json'
    if not reg_path.is_file():
        raise SystemExit('FEHLER Finalschutz: Seasons.json fehlt.')
    reg=load_json(reg_path)
    season=str(reg.get('currentSeasonId') or '').strip()
    if not season:
        raise SystemExit('FEHLER Finalschutz: aktive Saison fehlt in Seasons.json.')

    finals_dir=data/'FinalMatches'
    files=[]
    if finals_dir.is_dir():
        files=sorted(finals_dir.glob(season+'__*.json'))

    valid=[]
    match_ids=[]
    walkovers=0
    for p in files:
        try:
            obj=load_json(p)
        except Exception as e:
            raise SystemExit(f'FEHLER Finalschutz: Finalmatch-Datei nicht lesbar: {p.name}: {e}')
        if obj.get('format') != 'autodarts-match-analytics-final-match':
            raise SystemExit(f'FEHLER Finalschutz: ungültiges Format in {p.name}.')
        if str(obj.get('seasonId') or '').strip() != season:
            raise SystemExit(f'FEHLER Finalschutz: falsche Saison in {p.name}.')
        game=str(obj.get('gameId') or '').strip()
        if not game:
            raise SystemExit(f'FEHLER Finalschutz: gameId fehlt in {p.name}.')
        valid.append((p,obj))
        if obj.get('walkover'):
            walkovers += 1
        else:
            mid=find_match_id(obj.get('match'))
            if not mid:
                raise SystemExit(f'FEHLER Finalschutz: Match-ID fehlt im gespielten Finalmatch {p.name}.')
            match_ids.append(mid)

    expected=len(valid)
    html=html_path.read_text(encoding='utf-8', errors='replace')
    progress=[int(x) for x in re.findall(r'([0-5])\s*/\s*5\s*Finalspiele', html)]
    rendered=max(progress) if progress else 0
    if rendered < expected:
        raise SystemExit(f'ABBRUCH Finalschutz: OneDrive enthält {expected} Finalspiele, das neue HTML zeigt aber nur {rendered}/5. Bestehende Homepage wird NICHT überschrieben.')
    missing=[mid for mid in match_ids if mid not in html]
    if missing:
        raise SystemExit('ABBRUCH Finalschutz: gespeicherte Finalmatch-ID(s) fehlen im neuen HTML: '+', '.join(missing)+'. Bestehende Homepage wird NICHT überschrieben.')
    if expected and 'Finalspieltag' not in html:
        raise SystemExit('ABBRUCH Finalschutz: Finalspieltag fehlt im neuen HTML.')

    live=public_build_info(args.public_url)
    live_count=None
    if isinstance(live,dict) and str(live.get('activeSeasonId') or '') == season:
        try:
            live_count=int(live.get('finalMatchFileCount'))
        except Exception:
            live_count=None
    if live_count is None and isinstance(live,dict) and str(live.get("activeSeasonId") or "") == season:
        live_count=public_final_count_from_html(args.public_url)
    if not isinstance(live,dict) or not str(live.get('activeSeasonId') or '').strip():
        unidentified=public_final_count_from_html(args.public_url)
        if unidentified is not None and unidentified > expected:
            raise SystemExit('ABBRUCH Finalschutz: veröffentlichte Finalspiele ohne eindeutige Saison-ID; bitte Build-Metadaten prüfen.')
    if live_count is not None and live_count > expected:
        raise SystemExit(f'ABBRUCH Finalschutz: veröffentlichte Homepage kennt bereits {live_count} Finalspiele, der aktuelle OneDrive-Snapshot aber nur {expected}. Vermutlich temporärer Sync-Rückschritt. Bestehende Homepage bleibt online.')

    meta={
        'activeSeasonId': season,
        'finalMatchFileCount': expected,
        'playedFinalMatchCount': len(match_ids),
        'walkoverFinalMatchCount': walkovers,
        'renderedFinalCount': rendered,
        'finalMatchIds': match_ids,
        'previousPublishedFinalCount': live_count,
        'finalPublishProtection': True,
    }
    pathlib.Path(args.meta_out).write_text(json.dumps(meta,ensure_ascii=False,indent=2)+'\n',encoding='utf-8')
    print(f'OK Finalschutz: Saison {season}; OneDrive {expected}/5; HTML {rendered}/5; Matchdetails {len(match_ids)}; Walkover {walkovers}.')

if __name__=='__main__':
    main()
